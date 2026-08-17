package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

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
var _ ports.NodeWarReadRepository = (*Repository)(nil)
var _ ports.ImportJobRepository = (*Repository)(nil)
var _ ports.UsernameRepository = (*Repository)(nil)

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

func (r *Repository) CompleteImport(
	ctx context.Context,
	ownerID string,
	jobID string,
	war domain.NodeWar,
) (string, error) {
	return completeImport(ctx, r.pool, ownerID, jobID, war)
}

func (r *Repository) GetByID(
	ctx context.Context,
	ownerID string,
	nodeWarID string,
) (domain.NodeWarScores, error) {
	return getByID(ctx, r.pool, ownerID, nodeWarID)
}

func (r *Repository) ListByOwner(
	ctx context.Context,
	ownerID string,
) (domain.NodeWarList, error) {
	return listByOwner(ctx, r.pool, ownerID)
}

func (r *Repository) CreateUsername(
	ctx context.Context,
	userID string,
	username string,
	email string,
) error {
	return createUsername(ctx, r.pool, userID, username, email)
}

func (r *Repository) EmailByUsername(
	ctx context.Context,
	username string,
) (string, error) {
	return emailByUsername(ctx, r.pool, username)
}

type transactionBeginner interface {
	BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error)
}

type rowQueryer interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func listByOwner(
	ctx context.Context,
	database rowQueryer,
	ownerID string,
) (domain.NodeWarList, error) {
	ownerUUID, err := postgresUUID(ownerID)
	if err != nil {
		return domain.NodeWarList{}, err
	}

	var payload []byte
	err = database.QueryRow(
		ctx,
		`select coalesce(
			jsonb_agg(
				listed.item
				order by listed.war_date desc nulls last, listed.created_at desc
			),
			'[]'::jsonb
		)
		from (
			select
				nw.war_date,
				nw.created_at,
				jsonb_build_object(
					'id', nw.id,
					'war_date', nw.war_date,
					'result', nw.result,
					'source_file', nw.source_file,
					'warnings', coalesce(nw.ocr_metadata->'warnings', '[]'::jsonb),
					'player_count', (
						select count(*)
						from public.node_war_players player
						where player.node_war_id = nw.id
					),
					'created_at', nw.created_at
				) as item
			from public.node_wars nw
			where nw.user_id = $1
		) listed`,
		ownerUUID,
	).Scan(&payload)
	if err != nil {
		return domain.NodeWarList{}, fmt.Errorf("list node wars: %w", err)
	}

	var nodeWars []domain.NodeWarSummary
	if err := json.Unmarshal(payload, &nodeWars); err != nil {
		return domain.NodeWarList{}, fmt.Errorf("decode node war list: %w", err)
	}
	if nodeWars == nil {
		nodeWars = []domain.NodeWarSummary{}
	}
	for index := range nodeWars {
		nodeWars[index].NeedsReview = nodeWars[index].WarDate == nil ||
			nodeWars[index].Result == nil ||
			len(nodeWars[index].Warnings) > 0
	}
	return domain.NodeWarList{NodeWars: nodeWars, Count: len(nodeWars)}, nil
}

func getByID(
	ctx context.Context,
	database rowQueryer,
	ownerID string,
	nodeWarID string,
) (domain.NodeWarScores, error) {
	ownerUUID, err := postgresUUID(ownerID)
	if err != nil {
		return domain.NodeWarScores{}, err
	}
	nodeWarUUID, err := postgresUUID(nodeWarID)
	if err != nil {
		return domain.NodeWarScores{}, ports.ErrNodeWarNotFound
	}

	var payload []byte
	err = database.QueryRow(
		ctx,
		`select jsonb_build_object(
			'id', nw.id,
			'war_date', nw.war_date,
			'result', nw.result,
			'source_file', nw.source_file,
			'raw_date_text', nw.raw_date_text,
			'ocr_metadata', coalesce(nw.ocr_metadata, '{}'::jsonb),
			'created_at', nw.created_at,
			'players', coalesce((
				select jsonb_agg(
					jsonb_build_object(
						'id', player.id,
						'family_name', player.family_name,
						'class', player.class,
						'enemy_kill', player.enemy_kill,
						'death', player.death,
						'max_kill_streak', player.max_kill_streak,
						'damage_dealt', player.damage_dealt,
						'damage_taken', player.damage_taken,
						'cc_hits', player.cc_hits,
						'hp_healed', player.hp_healed,
						'ally_hp_healed', player.ally_hp_healed,
						'total_damage_to_fort', player.total_damage_to_fort,
						'cannon_hits', player.cannon_hits,
						'objects_destroyed_by_cannon', player.objects_destroyed_by_cannon,
						'max_cannon_hit_distance', player.max_cannon_hit_distance,
						'traps_triggered', player.traps_triggered,
						'time_dead_seconds', player.time_dead_seconds,
						'time_survived_seconds', player.time_survived_seconds,
						'source_y', player.source_y,
						'created_at', player.created_at
					)
					order by player.source_y nulls last, player.created_at, player.family_name
				)
				from public.node_war_players player
				where player.node_war_id = nw.id
			), '[]'::jsonb)
		)
		from public.node_wars nw
		where nw.id = $1
		  and nw.user_id = $2`,
		nodeWarUUID,
		ownerUUID,
	).Scan(&payload)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.NodeWarScores{}, ports.ErrNodeWarNotFound
	}
	if err != nil {
		return domain.NodeWarScores{}, fmt.Errorf("read node war scores: %w", err)
	}

	var scores domain.NodeWarScores
	if err := json.Unmarshal(payload, &scores); err != nil {
		return domain.NodeWarScores{}, fmt.Errorf("decode node war scores: %w", err)
	}
	if scores.Players == nil {
		scores.Players = []domain.NodeWarPlayerScore{}
	}
	scores.NeedsReview = scores.WarDate == nil ||
		scores.Result == nil ||
		len(scores.OCRMetadata.Warnings) > 0
	return scores, nil
}

func create(
	ctx context.Context,
	pool transactionBeginner,
	ownerID string,
	war domain.NodeWar,
) (string, error) {
	return createNodeWar(ctx, pool, ownerID, "", war)
}

func completeImport(
	ctx context.Context,
	pool transactionBeginner,
	ownerID string,
	jobID string,
	war domain.NodeWar,
) (string, error) {
	if strings.TrimSpace(jobID) == "" {
		return "", errors.New("import job ID is required")
	}
	return createNodeWar(ctx, pool, ownerID, jobID, war)
}

func createNodeWar(
	ctx context.Context,
	pool transactionBeginner,
	ownerID string,
	jobID string,
	war domain.NodeWar,
) (string, error) {
	ownerUUID, err := postgresUUID(ownerID)
	if err != nil {
		return "", err
	}
	var jobUUID pgtype.UUID
	if jobID != "" {
		jobUUID, err = postgresUUID(jobID)
		if err != nil {
			return "", fmt.Errorf("invalid import job ID: %w", err)
		}
	}
	metadata, err := json.Marshal(war.OCRMetadata)
	if err != nil {
		return "", fmt.Errorf("encode OCR metadata: %w", err)
	}
	if len(metadata) > maxOCRMetadataBytes {
		return "", errors.New("OCR metadata exceeds 16 KiB")
	}

	transaction, err := pool.BeginTx(ctx, pgx.TxOptions{})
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
		on conflict (war_date) do nothing
		returning id`,
		ownerUUID,
		war.WarDate,
		war.Result,
		war.SourceFile,
		war.RawDateText,
		json.RawMessage(metadata),
	).Scan(&nodeWarID)
	if errors.Is(err, pgx.ErrNoRows) {
		err = transaction.QueryRow(
			ctx,
			`select id
			from public.node_wars
			where war_date = $1
			  and user_id = $2`,
			war.WarDate,
			ownerUUID,
		).Scan(&nodeWarID)
		if errors.Is(err, pgx.ErrNoRows) {
			return "", errors.New(
				"node war date already belongs to another user",
			)
		}
	}
	if err != nil {
		return "", fmt.Errorf("find or create node war: %w", err)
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
			)
			on conflict (node_war_id, family_name) do nothing`,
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

	if jobID != "" {
		commandTag, err := transaction.Exec(
			ctx,
			`update public.node_war_import_jobs
			set status = 'completed',
				node_war_id = $1,
				finished_at = now(),
				updated_at = now(),
				error_code = null,
				error_message = null
			where id = $2
			  and user_id = $3
			  and status = 'processing'`,
			nodeWarID,
			jobUUID,
			ownerUUID,
		)
		if err != nil {
			return "", fmt.Errorf("complete import job: %w", err)
		}
		if commandTag.RowsAffected() != 1 {
			return "", ports.ErrImportJobStateConflict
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
