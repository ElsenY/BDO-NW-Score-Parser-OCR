package httpapi

import (
	"errors"
	"strings"
	"sync"
	"time"

	"bdo-node-war-score-parser/internal/core/ports"
	"bdo-node-war-score-parser/internal/helper"

	"github.com/gofiber/fiber/v2"
)

const maxAuthRequestBytes = 8 * 1024

type authRateEntry struct {
	count     int
	resetTime time.Time
}

// AuthRateLimiter provides basic single-process protection for registration,
// password login, and token refresh endpoints. A shared limiter is needed for
// multiple API replicas.
type AuthRateLimiter struct {
	mutex              sync.Mutex
	entries            map[string]authRateEntry
	window             time.Duration
	loginIPLimit       int
	loginUsernameLimit int
	registerIPLimit    int
	now                func() time.Time
}

func NewAuthRateLimiter(
	window time.Duration,
	loginIPLimit int,
	loginUsernameLimit int,
	registerIPLimit int,
) *AuthRateLimiter {
	return &AuthRateLimiter{
		entries:            make(map[string]authRateEntry),
		window:             window,
		loginIPLimit:       loginIPLimit,
		loginUsernameLimit: loginUsernameLimit,
		registerIPLimit:    registerIPLimit,
		now:                time.Now,
	}
}

func (l *AuthRateLimiter) AllowLogin(ip string, username string) bool {
	if l == nil {
		return true
	}
	return l.allow(
		[]string{"login-ip:" + ip, "login-user:" + strings.ToLower(strings.TrimSpace(username))},
		[]int{l.loginIPLimit, l.loginUsernameLimit},
	)
}

func (l *AuthRateLimiter) AllowRegistration(ip string) bool {
	if l == nil {
		return true
	}
	return l.allow([]string{"register-ip:" + ip}, []int{l.registerIPLimit})
}

func (l *AuthRateLimiter) AllowRefresh(ip string) bool {
	if l == nil {
		return true
	}
	return l.allow([]string{"refresh-ip:" + ip}, []int{l.loginIPLimit})
}

func (l *AuthRateLimiter) allow(keys []string, limits []int) bool {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	now := l.now()
	current := make([]authRateEntry, len(keys))
	for index, key := range keys {
		entry := l.entries[key]
		if entry.resetTime.IsZero() || !now.Before(entry.resetTime) {
			entry = authRateEntry{resetTime: now.Add(l.window)}
		}
		if limits[index] > 0 && entry.count >= limits[index] {
			return false
		}
		current[index] = entry
	}
	for index, key := range keys {
		current[index].count++
		l.entries[key] = current[index]
	}
	return true
}

type registerRequest struct {
	Email    string `json:"email"`
	Username string `json:"username"`
	Password string `json:"password"`
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type refreshRequest struct {
	RefreshToken string `json:"refresh_token"`
}

func registerHandler(
	auth ports.AuthUseCase,
	limiter *AuthRateLimiter,
) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if !limiter.AllowRegistration(c.IP()) {
			return fiber.NewError(fiber.StatusTooManyRequests, "too many registration attempts")
		}
		var request registerRequest
		if err := helper.DecodeStrictJSON(c, &request, maxAuthRequestBytes); err != nil {
			return err
		}
		result, err := auth.Register(
			c.UserContext(),
			request.Email,
			request.Username,
			request.Password,
		)
		switch {
		case errors.Is(err, ports.ErrInvalidAuthInput):
			return fiber.NewError(fiber.StatusBadRequest, "invalid registration request")
		case errors.Is(err, ports.ErrUsernameUnavailable):
			return fiber.NewError(fiber.StatusConflict, "username is unavailable")
		case errors.Is(err, ports.ErrRegistrationRejected):
			return fiber.NewError(fiber.StatusBadRequest, "registration could not be completed")
		case err != nil:
			return fiber.NewError(
				fiber.StatusServiceUnavailable,
				"authentication service is unavailable",
			)
		}
		if result.ConfirmationRequired {
			return c.Status(fiber.StatusAccepted).JSON(fiber.Map{
				"status": "email_confirmation_required",
			})
		}
		if result.Session == nil {
			return fiber.NewError(
				fiber.StatusServiceUnavailable,
				"authentication service is unavailable",
			)
		}
		c.Set(fiber.HeaderCacheControl, "no-store")
		return c.Status(fiber.StatusCreated).JSON(result.Session)
	}
}

func loginHandler(
	auth ports.AuthUseCase,
	limiter *AuthRateLimiter,
) fiber.Handler {
	return func(c *fiber.Ctx) error {
		var request loginRequest
		if err := helper.DecodeStrictJSON(c, &request, maxAuthRequestBytes); err != nil {
			return err
		}
		if !limiter.AllowLogin(c.IP(), request.Username) {
			return fiber.NewError(fiber.StatusTooManyRequests, "too many login attempts")
		}
		session, err := auth.Login(c.UserContext(), request.Username, request.Password)
		switch {
		case errors.Is(err, ports.ErrInvalidAuthInput):
			return fiber.NewError(fiber.StatusBadRequest, "invalid login request")
		case errors.Is(err, ports.ErrInvalidCredentials):
			return fiber.NewError(fiber.StatusUnauthorized, "invalid username or password")
		case err != nil:
			return fiber.NewError(
				fiber.StatusServiceUnavailable,
				"authentication service is unavailable",
			)
		}
		c.Set(fiber.HeaderCacheControl, "no-store")
		return c.JSON(session)
	}
}

func refreshHandler(
	auth ports.AuthUseCase,
	limiter *AuthRateLimiter,
) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if !limiter.AllowRefresh(c.IP()) {
			return fiber.NewError(fiber.StatusTooManyRequests, "too many refresh attempts")
		}
		var request refreshRequest
		if err := helper.DecodeStrictJSON(c, &request, maxAuthRequestBytes); err != nil {
			return err
		}
		session, err := auth.Refresh(c.UserContext(), request.RefreshToken)
		switch {
		case errors.Is(err, ports.ErrInvalidAuthInput):
			return fiber.NewError(fiber.StatusBadRequest, "invalid refresh request")
		case errors.Is(err, ports.ErrInvalidRefreshToken):
			return fiber.NewError(fiber.StatusUnauthorized, "invalid refresh token")
		case err != nil:
			return fiber.NewError(
				fiber.StatusServiceUnavailable,
				"authentication service is unavailable",
			)
		}
		c.Set(fiber.HeaderCacheControl, "no-store")
		return c.JSON(session)
	}
}
