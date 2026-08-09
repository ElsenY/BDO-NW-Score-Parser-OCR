package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"bdo-node-war-score-parser/internal/core/domain"
	"bdo-node-war-score-parser/internal/core/ports"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

const maxOCRMetadataBytes = 16 * 1024

type Repository struct {
	pool *pgxpool.Pool
}

var _ ports.NodeWarRepository = (*Repository)(nil)

func New(ctx context.Context, databaseURL string) (*Repository, error) {
	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse DATABASE_URL: %w", err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("create PostgreSQL pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("connect to PostgreSQL: %w", err)
	}
	return &Repository{pool: pool}, nil
}

func (r *Repository) Close() {
	r.pool.Close()
}

func (r *Repository) Create(
	ctx context.Context,
	ownerID string,
	war domain.NodeWar,
) (string, error) {
	ownerUUID, err := postgresUUID(ownerID)
	if err != nil {
		return "", err
	}
	metadata, err := json.Marshal(war.OCRMetadata)
	if err != nil {
		return "", fmt.Errorf("encode OCR metadata: %w", err)
	}
	if len(metadata) > maxOCRMetadataBytes {
		return "", errors.New("OCR metadata exceeds 16 KiB")
	}

	transaction, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return "", fmt.Errorf("begin node war transaction: %w", err)
	}
	defer func() { _ = transaction.Rollback(ctx) }()

	var nodeWarID pgtype.UUID
	err = transaction.QueryRow(
		ctx,
		`insert into public.node_wars (
			user_id,
			war_date,
			result,
			source_file,
			raw_date_text,
			ocr_metadata
		) values ($1, $2, $3, $4, $5, $6)
		returning id`,
		ownerUUID,
		war.WarDate,
		war.Result,
		war.SourceFile,
		war.RawDateText,
		json.RawMessage(metadata),
	).Scan(&nodeWarID)
	if err != nil {
		return "", err
	}

	for index, player := range war.Players {
		_, err := transaction.Exec(
			ctx,
			`insert into public.node_war_players (
				node_war_id,
				family_name,
				class,
				enemy_kill,
				death,
				max_kill_streak,
				damage_dealt,
				damage_taken,
				cc_hits,
				hp_healed,
				ally_hp_healed,
				total_damage_to_fort,
				cannon_hits,
				objects_destroyed_by_cannon,
				max_cannon_hit_distance,
				traps_triggered,
				time_dead_seconds,
				time_survived_seconds,
				source_y
			) values (
				$1, $2, $3, $4, $5, $6, $7, $8, $9, $10,
				$11, $12, $13, $14, $15, $16, $17, $18, $19
			)`,
			nodeWarID,
			player.FamilyName,
			player.Class,
			player.EnemyKill,
			player.Death,
			player.MaxKillStreak,
			player.DamageDealt,
			player.DamageTaken,
			player.CCHits,
			player.HPHealed,
			player.AllyHPHealed,
			player.TotalDamageToFort,
			player.CannonHits,
			player.ObjectsDestroyedByCannon,
			player.MaxCannonHitDistance,
			player.TrapsTriggered,
			player.TimeDeadSeconds,
			player.TimeSurvivedSeconds,
			player.SourceY,
		)
		if err != nil {
			return "", fmt.Errorf("insert player %d: %w", index, err)
		}
	}

	if err := transaction.Commit(ctx); err != nil {
		return "", fmt.Errorf("commit node war transaction: %w", err)
	}
	return nodeWarID.String(), nil
}

func postgresUUID(value string) (pgtype.UUID, error) {
	parsed, err := uuid.Parse(value)
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("invalid owner UUID: %w", err)
	}
	var bytes [16]byte
	copy(bytes[:], parsed[:])
	return pgtype.UUID{Bytes: bytes, Valid: true}, nil
}
