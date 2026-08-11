package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"
)

var ErrInvalidOCRResult = errors.New("invalid OCR result")

type rawScoreboard struct {
	Date              string                `json:"date"`
	Result            string                `json:"result"`
	RawDateText       string                `json:"raw_date_text"`
	ParserVersion     string                `json:"parser_version"`
	Anchor            rawAnchor             `json:"anchor"`
	TableBox          []int                 `json:"table_box"`
	Image             rawImage              `json:"image"`
	ClassRecognition  *OCRClassRecognition  `json:"class_recognition"`
	FamilyRecognition *OCRFamilyRecognition `json:"family_recognition"`
	Warnings          []string              `json:"warnings"`
	Rows              []rawPlayer           `json:"rows"`
}

type rawAnchor struct {
	Confidence float64 `json:"confidence"`
	Box        []int   `json:"box"`
}

type rawImage struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

type rawPlayer struct {
	FamilyName               string `json:"family_name"`
	Class                    string `json:"class"`
	EnemyKill                string `json:"enemy_kill"`
	Death                    string `json:"death"`
	MaxKillStreak            string `json:"max_kill_streak"`
	DamageDealt              string `json:"damage_dealt"`
	DamageTaken              string `json:"damage_taken"`
	CCHits                   string `json:"cc_hits"`
	HPHealed                 string `json:"hp_healed"`
	AllyHPHealed             string `json:"ally_hp_healed"`
	TotalDamageToFort        string `json:"total_damage_to_fort"`
	CannonHits               string `json:"cannon_hits"`
	ObjectsDestroyedByCannon string `json:"objects_destroyed_by_cannon"`
	MaxCannonHitDistance     string `json:"max_cannon_hit_distance"`
	TrapsTriggered           string `json:"traps_triggered"`
	TimeDead                 string `json:"time_dead"`
	TimeSurvived             string `json:"time_survived"`
	Y                        *int32 `json:"y"`
}

func NormalizeScoreboard(
	raw []byte,
	sourceFile string,
) (NodeWar, error) {
	var payload rawScoreboard
	if err := json.Unmarshal(raw, &payload); err != nil {
		return NodeWar{}, invalid("payload", err)
	}
	if len(payload.Rows) == 0 {
		return NodeWar{}, invalid("rows", errors.New("at least one player is required"))
	}

	warDate, err := parseDate(payload.Date)
	if err != nil {
		return NodeWar{}, invalid("date", err)
	}
	result, err := parseResult(payload.Result)
	if err != nil {
		return NodeWar{}, invalid("result", err)
	}

	sourceFile = filepath.Base(strings.TrimSpace(sourceFile))
	if sourceFile == "." || sourceFile == "" || len(sourceFile) > 255 {
		return NodeWar{}, invalid("source_file", errors.New("invalid source filename"))
	}
	players := make([]NodeWarPlayer, 0, len(payload.Rows))
	seenFamilies := make(map[string]struct{}, len(payload.Rows))
	for index, row := range payload.Rows {
		player, err := normalizePlayer(row)
		if err != nil {
			return NodeWar{}, fmt.Errorf("%w: rows[%d].%v", ErrInvalidOCRResult, index, err)
		}
		if _, exists := seenFamilies[player.FamilyName]; exists {
			return NodeWar{}, invalid(
				fmt.Sprintf("rows[%d].family_name", index),
				errors.New("duplicate family name"),
			)
		}
		seenFamilies[player.FamilyName] = struct{}{}
		players = append(players, player)
	}

	metadata := allowedMetadata(payload, len(players))
	if playersHaveMissingValues(players) {
		metadata.Warnings = appendWarning(metadata.Warnings, "missing_player_values")
	}
	needsReview := warDate == nil || result == nil || len(metadata.Warnings) > 0

	rawDateText := strings.TrimSpace(payload.RawDateText)
	if len(rawDateText) > 200 {
		rawDateText = rawDateText[:200]
	}

	return NodeWar{
		WarDate:     warDate,
		Result:      result,
		SourceFile:  sourceFile,
		RawDateText: rawDateText,
		NeedsReview: needsReview,
		OCRMetadata: metadata,
		Players:     players,
	}, nil
}

func normalizePlayer(row rawPlayer) (NodeWarPlayer, error) {
	familyName := norm.NFC.String(strings.TrimSpace(row.FamilyName))
	if familyName == "" {
		return NodeWarPlayer{}, errors.New("family_name: must not be blank")
	}
	if len(familyName) > 200 {
		return NodeWarPlayer{}, errors.New("family_name: exceeds 200 characters")
	}

	class := optionalText(row.Class, 100)
	enemyKill, err := parseInt32(row.EnemyKill)
	if err != nil {
		return NodeWarPlayer{}, fmt.Errorf("enemy_kill: %w", err)
	}
	death, err := parseInt32(row.Death)
	if err != nil {
		return NodeWarPlayer{}, fmt.Errorf("death: %w", err)
	}
	maxKillStreak, err := parseInt32(row.MaxKillStreak)
	if err != nil {
		return NodeWarPlayer{}, fmt.Errorf("max_kill_streak: %w", err)
	}
	damageDealt, err := parseInt64(row.DamageDealt)
	if err != nil {
		return NodeWarPlayer{}, fmt.Errorf("damage_dealt: %w", err)
	}
	damageTaken, err := parseInt64(row.DamageTaken)
	if err != nil {
		return NodeWarPlayer{}, fmt.Errorf("damage_taken: %w", err)
	}
	ccHits, err := parseInt32(row.CCHits)
	if err != nil {
		return NodeWarPlayer{}, fmt.Errorf("cc_hits: %w", err)
	}
	hpHealed, err := parseInt64(row.HPHealed)
	if err != nil {
		return NodeWarPlayer{}, fmt.Errorf("hp_healed: %w", err)
	}
	allyHPHealed, err := parseInt64(row.AllyHPHealed)
	if err != nil {
		return NodeWarPlayer{}, fmt.Errorf("ally_hp_healed: %w", err)
	}
	totalDamageToFort, err := parseInt64(row.TotalDamageToFort)
	if err != nil {
		return NodeWarPlayer{}, fmt.Errorf("total_damage_to_fort: %w", err)
	}
	cannonHits, err := parseInt32(row.CannonHits)
	if err != nil {
		return NodeWarPlayer{}, fmt.Errorf("cannon_hits: %w", err)
	}
	objectsDestroyed, err := parseInt32(row.ObjectsDestroyedByCannon)
	if err != nil {
		return NodeWarPlayer{}, fmt.Errorf("objects_destroyed_by_cannon: %w", err)
	}
	maxDistance, err := parseFloat(row.MaxCannonHitDistance)
	if err != nil {
		return NodeWarPlayer{}, fmt.Errorf("max_cannon_hit_distance: %w", err)
	}
	trapsTriggered, err := parseInt32(row.TrapsTriggered)
	if err != nil {
		return NodeWarPlayer{}, fmt.Errorf("traps_triggered: %w", err)
	}
	timeDead, err := parseDuration(row.TimeDead)
	if err != nil {
		return NodeWarPlayer{}, fmt.Errorf("time_dead: %w", err)
	}
	timeSurvived, err := parseDuration(row.TimeSurvived)
	if err != nil {
		return NodeWarPlayer{}, fmt.Errorf("time_survived: %w", err)
	}
	if row.Y != nil && *row.Y < 0 {
		return NodeWarPlayer{}, errors.New("y: must not be negative")
	}

	return NodeWarPlayer{
		FamilyName:               familyName,
		Class:                    class,
		EnemyKill:                enemyKill,
		Death:                    death,
		MaxKillStreak:            maxKillStreak,
		DamageDealt:              damageDealt,
		DamageTaken:              damageTaken,
		CCHits:                   ccHits,
		HPHealed:                 hpHealed,
		AllyHPHealed:             allyHPHealed,
		TotalDamageToFort:        totalDamageToFort,
		CannonHits:               cannonHits,
		ObjectsDestroyedByCannon: objectsDestroyed,
		MaxCannonHitDistance:     maxDistance,
		TrapsTriggered:           trapsTriggered,
		TimeDeadSeconds:          timeDead,
		TimeSurvivedSeconds:      timeSurvived,
		SourceY:                  row.Y,
	}, nil
}

func parseDate(value string) (*time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}
	parsed, err := time.Parse("2006-01-02", value)
	if err != nil {
		return nil, errors.New("must use YYYY-MM-DD")
	}
	return &parsed, nil
}

func parseResult(value string) (*string, error) {
	value = strings.ToUpper(strings.TrimSpace(value))
	if value == "" {
		return nil, nil
	}
	if value != "WIN" && value != "LOSE" {
		return nil, errors.New("must be WIN or LOSE")
	}
	return &value, nil
}

func parseInt32(value string) (*int32, error) {
	parsed, err := parseScaledInteger(value, math.MaxInt32)
	if err != nil || parsed == nil {
		return nil, err
	}
	converted := int32(*parsed)
	return &converted, nil
}

func parseInt64(value string) (*int64, error) {
	return parseScaledInteger(value, math.MaxInt64)
}

func parseScaledInteger(value string, maximum int64) (*int64, error) {
	number, multiplier, empty, err := metricParts(value)
	if err != nil || empty {
		return nil, err
	}

	rational, ok := new(big.Rat).SetString(number)
	if !ok {
		return nil, errors.New("must be a number")
	}
	rational.Mul(rational, big.NewRat(multiplier, 1))
	if !rational.IsInt() {
		return nil, errors.New("must resolve to a whole number")
	}
	integer := rational.Num()
	if !integer.IsInt64() || integer.Sign() < 0 || integer.Int64() > maximum {
		return nil, errors.New("is outside the supported range")
	}
	result := integer.Int64()
	return &result, nil
}

func parseFloat(value string) (*float64, error) {
	number, multiplier, empty, err := metricParts(value)
	if err != nil || empty {
		return nil, err
	}
	parsed, err := strconv.ParseFloat(number, 64)
	if err != nil || math.IsInf(parsed, 0) || math.IsNaN(parsed) {
		return nil, errors.New("must be a number")
	}
	parsed *= float64(multiplier)
	if parsed < 0 || math.IsInf(parsed, 0) {
		return nil, errors.New("is outside the supported range")
	}
	return &parsed, nil
}

func metricParts(value string) (string, int64, bool, error) {
	value = strings.ToUpper(strings.TrimSpace(value))
	if value == "" {
		return "", 1, true, nil
	}
	value = strings.ReplaceAll(value, " ", "")
	if strings.ContainsAny(value, "%+-") {
		if strings.HasPrefix(value, "+") && !strings.ContainsAny(value[1:], "%+-") {
			value = value[1:]
		} else {
			return "", 0, false, errors.New("must be non-negative")
		}
	}

	multiplier := int64(1)
	hasSuffix := false
	if len(value) > 0 {
		switch value[len(value)-1] {
		case 'K':
			multiplier, hasSuffix = 1_000, true
		case 'M':
			multiplier, hasSuffix = 1_000_000, true
		case 'B':
			multiplier, hasSuffix = 1_000_000_000, true
		}
	}
	if hasSuffix {
		value = value[:len(value)-1]
	}
	if value == "" {
		return "", 0, false, errors.New("must be a number")
	}

	if strings.Contains(value, ",") {
		switch {
		case strings.Contains(value, "."):
			value = strings.ReplaceAll(value, ",", "")
		case hasSuffix && len(value)-strings.LastIndex(value, ",")-1 != 3:
			value = strings.Replace(value, ",", ".", 1)
		default:
			value = strings.ReplaceAll(value, ",", "")
		}
	}
	return value, multiplier, false, nil
}

func parseDuration(value string) (*int32, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}
	parts := strings.Split(value, ":")
	if len(parts) != 2 {
		return nil, errors.New("must use MM:SS")
	}
	minutes, minutesErr := strconv.Atoi(parts[0])
	seconds, secondsErr := strconv.Atoi(parts[1])
	if minutesErr != nil || secondsErr != nil || minutes < 0 || seconds < 0 || seconds > 59 {
		return nil, errors.New("must use valid MM:SS")
	}
	total := int64(minutes)*60 + int64(seconds)
	if total > math.MaxInt32 {
		return nil, errors.New("is outside the supported range")
	}
	result := int32(total)
	return &result, nil
}

func optionalText(value string, maximum int) *string {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	if len(value) > maximum {
		value = value[:maximum]
	}
	return &value
}

func allowedMetadata(payload rawScoreboard, playerCount int) OCRMetadata {
	metadata := OCRMetadata{SchemaVersion: 1, ParserVersion: strings.TrimSpace(payload.ParserVersion)}
	if metadata.ParserVersion == "" || len(metadata.ParserVersion) > 50 {
		metadata.ParserVersion = "unknown"
	}

	if payload.Anchor.Confidence >= 0 && payload.Anchor.Confidence <= 1 {
		if box, ok := validBox(payload.Anchor.Box); ok {
			metadata.Anchor = &OCRAnchor{Confidence: payload.Anchor.Confidence, Box: box}
		}
	}
	if box, ok := validBox(payload.TableBox); ok {
		metadata.TableBox = &box
	}
	if payload.Image.Width > 0 && payload.Image.Height > 0 &&
		payload.Image.Width <= 100_000 && payload.Image.Height <= 100_000 {
		metadata.Image = &OCRImage{Width: payload.Image.Width, Height: payload.Image.Height}
	}
	if payload.ClassRecognition != nil &&
		payload.ClassRecognition.Matched >= 0 &&
		payload.ClassRecognition.Ambiguous >= 0 &&
		payload.ClassRecognition.Matched+payload.ClassRecognition.Ambiguous <= playerCount {
		value := *payload.ClassRecognition
		metadata.ClassRecognition = &value
	}
	if payload.FamilyRecognition != nil &&
		payload.FamilyRecognition.Verified >= 0 &&
		payload.FamilyRecognition.Corrected >= 0 &&
		payload.FamilyRecognition.Ambiguous >= 0 &&
		payload.FamilyRecognition.Verified+
			payload.FamilyRecognition.Corrected+
			payload.FamilyRecognition.Ambiguous <= playerCount {
		value := *payload.FamilyRecognition
		metadata.FamilyRecognition = &value
	}

	allowedWarnings := map[string]struct{}{
		"ambiguous_class_icons":  {},
		"ambiguous_family_names": {},
		"date_not_detected":      {},
		"missing_player_values":  {},
		"result_not_detected":    {},
	}
	seen := make(map[string]struct{})
	for _, warning := range payload.Warnings {
		warning = strings.TrimSpace(warning)
		if _, allowed := allowedWarnings[warning]; !allowed {
			continue
		}
		if _, exists := seen[warning]; exists {
			continue
		}
		seen[warning] = struct{}{}
		metadata.Warnings = append(metadata.Warnings, warning)
		if len(metadata.Warnings) == 16 {
			break
		}
	}
	if strings.TrimSpace(payload.Date) == "" {
		metadata.Warnings = appendWarning(metadata.Warnings, "date_not_detected")
	}
	if strings.TrimSpace(payload.Result) == "" {
		metadata.Warnings = appendWarning(metadata.Warnings, "result_not_detected")
	}
	return metadata
}

func playersHaveMissingValues(players []NodeWarPlayer) bool {
	for _, player := range players {
		if player.Class == nil ||
			player.EnemyKill == nil ||
			player.Death == nil ||
			player.MaxKillStreak == nil ||
			player.DamageDealt == nil ||
			player.DamageTaken == nil ||
			player.CCHits == nil ||
			player.HPHealed == nil ||
			player.AllyHPHealed == nil ||
			player.TotalDamageToFort == nil ||
			player.CannonHits == nil ||
			player.ObjectsDestroyedByCannon == nil ||
			player.MaxCannonHitDistance == nil ||
			player.TrapsTriggered == nil ||
			player.TimeDeadSeconds == nil ||
			player.TimeSurvivedSeconds == nil {
			return true
		}
	}
	return false
}

func validBox(values []int) ([4]int, bool) {
	var box [4]int
	if len(values) != 4 {
		return box, false
	}
	copy(box[:], values)
	for _, coordinate := range box {
		if coordinate < 0 || coordinate > 100_000 {
			return [4]int{}, false
		}
	}
	if box[2] < box[0] || box[3] < box[1] {
		return [4]int{}, false
	}
	return box, true
}

func appendWarning(warnings []string, warning string) []string {
	for _, existing := range warnings {
		if existing == warning {
			return warnings
		}
	}
	return append(warnings, warning)
}

func invalid(field string, err error) error {
	return fmt.Errorf("%w: %s: %v", ErrInvalidOCRResult, field, err)
}
