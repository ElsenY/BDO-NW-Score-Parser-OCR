package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"bdo-node-war-score-parser/internal/core/domain"
	"bdo-node-war-score-parser/internal/core/ports"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

const importJobJSON = `jsonb_build_object(
	'job_id', job.id,
	'original_filename', job.original_filename,
	'status', job.status,
	'submitted_at', job.submitted_at,
	'started_at', job.started_at,
	'finished_at', job.finished_at,
	'updated_at', job.updated_at,
	'result', case
		when job.status = 'completed' then jsonb_build_object(
			'id', nw.id,
			'war_date', nw.war_date,
			'result', nw.result,
			'needs_review',
				nw.war_date is null
				or nw.result is null
				or jsonb_array_length(
					coalesce(nw.ocr_metadata->'warnings', '[]'::jsonb)
				) > 0,
			'player_count', (
				select count(*)
				from public.node_war_players player
				where player.node_war_id = nw.id
			)
		)
		else null
	end,
	'error', case
		when job.status = 'failed' then jsonb_build_object(
			'code', job.error_code,
			'message', job.error_message
		)
		else null
	end
)`

type commandExecuter interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

func (r *Repository) CreateImportJobs(
	ctx context.Context,
	ownerID string,
	originalFilenames []string,
) ([]domain.ImportJob, error) {
	return createImportJobs(ctx, r.pool, ownerID, originalFilenames)
}

func (r *Repository) MarkImportJobProcessing(
	ctx context.Context,
	ownerID string,
	jobID string,
) error {
	return markImportJobProcessing(ctx, r.pool, ownerID, jobID)
}

func markImportJobProcessing(
	ctx context.Context,
	database commandExecuter,
	ownerID string,
	jobID string,
) error {
	ownerUUID, jobUUID, err := importJobUUIDs(ownerID, jobID)
	if err != nil {
		return err
	}
	commandTag, err := database.Exec(
		ctx,
		`update public.node_war_import_jobs
		set status = 'processing',
			started_at = now(),
			updated_at = now()
		where id = $1
		  and user_id = $2
		  and status = 'queued'`,
		jobUUID,
		ownerUUID,
	)
	if err != nil {
		return fmt.Errorf("mark import job processing: %w", err)
	}
	if commandTag.RowsAffected() != 1 {
		return ports.ErrImportJobStateConflict
	}
	return nil
}

func (r *Repository) MarkImportJobFailed(
	ctx context.Context,
	ownerID string,
	jobID string,
	failure domain.ImportJobFailure,
) error {
	return markImportJobFailed(ctx, r.pool, ownerID, jobID, failure)
}

func markImportJobFailed(
	ctx context.Context,
	database commandExecuter,
	ownerID string,
	jobID string,
	failure domain.ImportJobFailure,
) error {
	ownerUUID, jobUUID, err := importJobUUIDs(ownerID, jobID)
	if err != nil {
		return err
	}
	errorCode := strings.TrimSpace(failure.Code)
	if errorCode == "" {
		return errors.New("import job failure code is required")
	}
	commandTag, err := database.Exec(
		ctx,
		`update public.node_war_import_jobs
		set status = 'failed',
			finished_at = now(),
			updated_at = now(),
			error_code = $1,
			error_message = $2
		where id = $3
		  and user_id = $4
		  and status in ('queued', 'processing')`,
		errorCode,
		strings.TrimSpace(failure.Message),
		jobUUID,
		ownerUUID,
	)
	if err != nil {
		return fmt.Errorf("mark import job failed: %w", err)
	}
	if commandTag.RowsAffected() != 1 {
		return ports.ErrImportJobStateConflict
	}
	return nil
}

func (r *Repository) GetImportJob(
	ctx context.Context,
	ownerID string,
	jobID string,
) (domain.ImportJob, error) {
	return getImportJob(ctx, r.pool, ownerID, jobID)
}

func (r *Repository) ListImportJobs(
	ctx context.Context,
	ownerID string,
	limit int,
) (domain.ImportJobList, error) {
	return listImportJobs(ctx, r.pool, ownerID, limit)
}

func (r *Repository) FailInterruptedImportJobs(ctx context.Context) (int64, error) {
	return failInterruptedImportJobs(ctx, r.pool)
}

func failInterruptedImportJobs(
	ctx context.Context,
	database commandExecuter,
) (int64, error) {
	commandTag, err := database.Exec(
		ctx,
		`update public.node_war_import_jobs
		set status = 'failed',
			finished_at = now(),
			updated_at = now(),
			error_code = 'worker_interrupted',
			error_message = 'Image processing was interrupted'
		where status in ('queued', 'processing')`,
	)
	if err != nil {
		return 0, fmt.Errorf("fail interrupted import jobs: %w", err)
	}
	return commandTag.RowsAffected(), nil
}

func createImportJobs(
	ctx context.Context,
	pool transactionBeginner,
	ownerID string,
	originalFilenames []string,
) ([]domain.ImportJob, error) {
	if len(originalFilenames) == 0 {
		return nil, errors.New("at least one import job is required")
	}
	ownerUUID, err := postgresUUID(ownerID)
	if err != nil {
		return nil, err
	}
	transaction, err := pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, fmt.Errorf("begin import job transaction: %w", err)
	}
	defer func() { _ = transaction.Rollback(ctx) }()

	jobs := make([]domain.ImportJob, 0, len(originalFilenames))
	for _, originalFilename := range originalFilenames {
		var payload []byte
		err := transaction.QueryRow(
			ctx,
			`insert into public.node_war_import_jobs (
				user_id,
				original_filename
			) values ($1, $2)
			returning jsonb_build_object(
				'job_id', id,
				'original_filename', original_filename,
				'status', status,
				'submitted_at', submitted_at,
				'updated_at', updated_at
			)`,
			ownerUUID,
			originalFilename,
		).Scan(&payload)
		if err != nil {
			return nil, fmt.Errorf("create import job: %w", err)
		}
		var job domain.ImportJob
		if err := json.Unmarshal(payload, &job); err != nil {
			return nil, fmt.Errorf("decode created import job: %w", err)
		}
		jobs = append(jobs, job)
	}

	if err := transaction.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit import jobs: %w", err)
	}
	return jobs, nil
}

func getImportJob(
	ctx context.Context,
	database rowQueryer,
	ownerID string,
	jobID string,
) (domain.ImportJob, error) {
	ownerUUID, jobUUID, err := importJobUUIDs(ownerID, jobID)
	if err != nil {
		return domain.ImportJob{}, ports.ErrImportJobNotFound
	}
	var payload []byte
	err = database.QueryRow(
		ctx,
		`select `+importJobJSON+`
		from public.node_war_import_jobs job
		left join public.node_wars nw on nw.id = job.node_war_id
		where job.id = $1
		  and job.user_id = $2`,
		jobUUID,
		ownerUUID,
	).Scan(&payload)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ImportJob{}, ports.ErrImportJobNotFound
	}
	if err != nil {
		return domain.ImportJob{}, fmt.Errorf("get import job: %w", err)
	}
	var job domain.ImportJob
	if err := json.Unmarshal(payload, &job); err != nil {
		return domain.ImportJob{}, fmt.Errorf("decode import job: %w", err)
	}
	return job, nil
}

func listImportJobs(
	ctx context.Context,
	database rowQueryer,
	ownerID string,
	limit int,
) (domain.ImportJobList, error) {
	ownerUUID, err := postgresUUID(ownerID)
	if err != nil {
		return domain.ImportJobList{}, err
	}
	if limit <= 0 {
		return domain.ImportJobList{}, errors.New("import job list limit must be positive")
	}
	var payload []byte
	err = database.QueryRow(
		ctx,
		`select coalesce(
			jsonb_agg(listed.item order by listed.submitted_at desc),
			'[]'::jsonb
		)
		from (
			select
				job.submitted_at,
				`+importJobJSON+` as item
			from public.node_war_import_jobs job
			left join public.node_wars nw on nw.id = job.node_war_id
			where job.user_id = $1
			order by job.submitted_at desc
			limit $2
		) listed`,
		ownerUUID,
		limit,
	).Scan(&payload)
	if err != nil {
		return domain.ImportJobList{}, fmt.Errorf("list import jobs: %w", err)
	}
	var jobs []domain.ImportJob
	if err := json.Unmarshal(payload, &jobs); err != nil {
		return domain.ImportJobList{}, fmt.Errorf("decode import job list: %w", err)
	}
	if jobs == nil {
		jobs = []domain.ImportJob{}
	}
	return domain.ImportJobList{Jobs: jobs, Count: len(jobs)}, nil
}

func importJobUUIDs(
	ownerID string,
	jobID string,
) (pgtype.UUID, pgtype.UUID, error) {
	ownerUUID, err := postgresUUID(ownerID)
	if err != nil {
		return pgtype.UUID{}, pgtype.UUID{}, err
	}
	jobUUID, err := postgresUUID(jobID)
	if err != nil {
		return pgtype.UUID{}, pgtype.UUID{}, fmt.Errorf("invalid import job ID: %w", err)
	}
	return ownerUUID, jobUUID, nil
}
