package domain

import "time"

type NodeWarList struct {
	NodeWars []NodeWarSummary `json:"node_wars"`
	Count    int              `json:"count"`
}

type NodeWarSummary struct {
	ID          string    `json:"id"`
	WarDate     *string   `json:"war_date"`
	Result      *string   `json:"result"`
	SourceFile  *string   `json:"source_file"`
	NeedsReview bool      `json:"needs_review"`
	PlayerCount int       `json:"player_count"`
	CreatedAt   time.Time `json:"created_at"`
	Warnings    []string  `json:"warnings,omitempty"`
}

type NodeWarScores struct {
	ID          string               `json:"id"`
	WarDate     *string              `json:"war_date"`
	Result      *string              `json:"result"`
	SourceFile  *string              `json:"source_file"`
	RawDateText *string              `json:"raw_date_text"`
	NeedsReview bool                 `json:"needs_review"`
	OCRMetadata OCRMetadata          `json:"ocr_metadata"`
	CreatedAt   time.Time            `json:"created_at"`
	Players     []NodeWarPlayerScore `json:"players"`
}

type NodeWarPlayerScore struct {
	ID                       string    `json:"id"`
	FamilyName               string    `json:"family_name"`
	Class                    *string   `json:"class"`
	EnemyKill                *int32    `json:"enemy_kill"`
	Death                    *int32    `json:"death"`
	MaxKillStreak            *int32    `json:"max_kill_streak"`
	DamageDealt              *int64    `json:"damage_dealt"`
	DamageTaken              *int64    `json:"damage_taken"`
	CCHits                   *int32    `json:"cc_hits"`
	HPHealed                 *int64    `json:"hp_healed"`
	AllyHPHealed             *int64    `json:"ally_hp_healed"`
	TotalDamageToFort        *int64    `json:"total_damage_to_fort"`
	CannonHits               *int32    `json:"cannon_hits"`
	ObjectsDestroyedByCannon *int32    `json:"objects_destroyed_by_cannon"`
	MaxCannonHitDistance     *float64  `json:"max_cannon_hit_distance"`
	TrapsTriggered           *int32    `json:"traps_triggered"`
	TimeDeadSeconds          *int32    `json:"time_dead_seconds"`
	TimeSurvivedSeconds      *int32    `json:"time_survived_seconds"`
	SourceY                  *int32    `json:"source_y"`
	CreatedAt                time.Time `json:"created_at"`
}
