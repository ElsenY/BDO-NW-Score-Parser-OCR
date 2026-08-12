package domain

// AuthSession is the Supabase session returned after a successful login or an
// immediately confirmed registration.
type AuthSession struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
}

type RegistrationResult struct {
	Session              *AuthSession
	ConfirmationRequired bool
}
