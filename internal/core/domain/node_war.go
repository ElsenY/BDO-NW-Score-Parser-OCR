package domain

import "time"

type NodeWar struct {
	WarDate     *time.Time
	Result      *string
	SourceFile  string
	RawDateText string
	NeedsReview bool
	OCRMetadata OCRMetadata
	Players     []NodeWarPlayer
}

type NodeWarPlayer struct {
	FamilyName               string
	Class                    *string
	EnemyKill                *int32
	Death                    *int32
	MaxKillStreak            *int32
	DamageDealt              *int64
	DamageTaken              *int64
	CCHits                   *int32
	HPHealed                 *int64
	AllyHPHealed             *int64
	TotalDamageToFort        *int64
	CannonHits               *int32
	ObjectsDestroyedByCannon *int32
	MaxCannonHitDistance     *float64
	TrapsTriggered           *int32
	TimeDeadSeconds          *int32
	TimeSurvivedSeconds      *int32
	SourceY                  *int32
}

type OCRMetadata struct {
	SchemaVersion     int                   `json:"schema_version"`
	ParserVersion     string                `json:"parser_version"`
	Anchor            *OCRAnchor            `json:"anchor,omitempty"`
	TableBox          *[4]int               `json:"table_box,omitempty"`
	Image             *OCRImage             `json:"image,omitempty"`
	ClassRecognition  *OCRClassRecognition  `json:"class_recognition,omitempty"`
	FamilyRecognition *OCRFamilyRecognition `json:"family_recognition,omitempty"`
	Warnings          []string              `json:"warnings,omitempty"`
}

type OCRAnchor struct {
	Confidence float64 `json:"confidence"`
	Box        [4]int  `json:"box"`
}

type OCRImage struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

type OCRClassRecognition struct {
	Matched   int `json:"matched"`
	Ambiguous int `json:"ambiguous"`
}

type OCRFamilyRecognition struct {
	Verified  int `json:"verified"`
	Corrected int `json:"corrected"`
	Ambiguous int `json:"ambiguous"`
}

type ImportedNodeWar struct {
	ID          string  `json:"id"`
	WarDate     *string `json:"war_date"`
	Result      *string `json:"result"`
	NeedsReview bool    `json:"needs_review"`
	PlayerCount int     `json:"player_count"`
}
