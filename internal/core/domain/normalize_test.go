package domain

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestNormalizeScoreboardConvertsOCRValuesAndAllowsMetadata(t *testing.T) {
	raw := []byte(`{
		"source":"/tmp/private/score.png",
		"date":"2026-08-09",
		"result":"WIN",
		"raw_date_text":"2026/08/09",
		"parser_version":"1.0.0",
		"anchor":{"text":"NODE WAR RESULT","confidence":0.98,"box":[120,80,420,116]},
		"table_box":[0,150,1920,1080],
		"image":{"width":1920,"height":1080},
		"class_recognition":{"matched":1,"ambiguous":0},
		"family_recognition":{"verified":0,"corrected":1,"ambiguous":0},
		"warnings":["not_allowlisted"],
		"rows":[{
			"family_name":"  APlayer  ",
			"class":"Ranger Succession",
			"enemy_kill":"12",
			"death":"3",
			"max_kill_streak":"5",
			"damage_dealt":"1.5K",
			"damage_taken":"2M",
			"cc_hits":"1,234",
			"hp_healed":"",
			"ally_hp_healed":"750",
			"total_damage_to_fort":"1.2B",
			"cannon_hits":"4",
			"objects_destroyed_by_cannon":"2",
			"max_cannon_hit_distance":"42.5",
			"traps_triggered":"7",
			"time_dead":"01:45",
			"time_survived":"12:03",
			"y":320
		}]
	}`)
	war, err := NormalizeScoreboard(raw, "score.png")
	if err != nil {
		t.Fatalf("normalize failed: %v", err)
	}
	if !war.NeedsReview {
		t.Fatal("war should need review because one player value is missing")
	}
	player := war.Players[0]
	if player.FamilyName != "APlayer" {
		t.Fatalf("family name = %q", player.FamilyName)
	}
	if player.DamageDealt == nil || *player.DamageDealt != 1500 {
		t.Fatalf("damage dealt = %v", player.DamageDealt)
	}
	if player.DamageTaken == nil || *player.DamageTaken != 2_000_000 {
		t.Fatalf("damage taken = %v", player.DamageTaken)
	}
	if player.CCHits == nil || *player.CCHits != 1234 {
		t.Fatalf("cc hits = %v", player.CCHits)
	}
	if player.HPHealed != nil {
		t.Fatalf("blank HP healed should become nil, got %v", player.HPHealed)
	}
	if player.TimeDeadSeconds == nil || *player.TimeDeadSeconds != 105 {
		t.Fatalf("time dead = %v", player.TimeDeadSeconds)
	}
	if war.OCRMetadata.FamilyRecognition == nil ||
		war.OCRMetadata.FamilyRecognition.Corrected != 1 {
		t.Fatalf("family recognition = %+v", war.OCRMetadata.FamilyRecognition)
	}
	if player.TimeSurvivedSeconds == nil || *player.TimeSurvivedSeconds != 723 {
		t.Fatalf("time survived = %v", player.TimeSurvivedSeconds)
	}

	metadata, err := json.Marshal(war.OCRMetadata)
	if err != nil {
		t.Fatal(err)
	}
	for _, excluded := range []string{"APlayer", "NODE WAR RESULT", "raw_date_text", "not_allowlisted"} {
		if strings.Contains(string(metadata), excluded) {
			t.Fatalf("metadata contains excluded value %q: %s", excluded, metadata)
		}
	}
}

func TestNormalizeScoreboardMarksIncompleteResultForReview(t *testing.T) {
	raw := []byte(`{
		"date":"",
		"result":"",
		"rows":[{"family_name":"APlayer"}]
	}`)

	war, err := NormalizeScoreboard(raw, "score.png")
	if err != nil {
		t.Fatalf("normalize failed: %v", err)
	}
	if !war.NeedsReview {
		t.Fatal("war should need review")
	}
	if len(war.OCRMetadata.Warnings) != 3 {
		t.Fatalf("warnings = %v", war.OCRMetadata.Warnings)
	}
}

func TestNormalizeScoreboardPreservesThaiAndNormalizesUnicodeFamilyNames(t *testing.T) {
	raw := []byte(`{
		"date":"2026-08-10",
		"result":"WIN",
		"rows":[
			{"family_name":"นักรบไทย"},
			{"family_name":"Cafe\u0301"}
		]
	}`)

	war, err := NormalizeScoreboard(raw, "score.png")
	if err != nil {
		t.Fatalf("normalize failed: %v", err)
	}
	if war.Players[0].FamilyName != "นักรบไทย" {
		t.Fatalf("Thai family name = %q", war.Players[0].FamilyName)
	}
	if war.Players[1].FamilyName != "Café" {
		t.Fatalf("normalized family name = %q", war.Players[1].FamilyName)
	}
}

func TestNormalizeScoreboardRejectsNonIntegralCount(t *testing.T) {
	raw := []byte(`{
		"date":"2026-08-09",
		"result":"WIN",
		"rows":[{"family_name":"APlayer","enemy_kill":"1.5"}]
	}`)

	_, err := NormalizeScoreboard(raw, "score.png")
	if !errors.Is(err, ErrInvalidOCRResult) {
		t.Fatalf("error = %v, want invalid OCR result", err)
	}
}
