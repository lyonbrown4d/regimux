package meta

import (
	"context"
	"errors"

	collectionlist "github.com/arcgolabs/collectionx/list"
	"github.com/arcgolabs/dbx"
	"github.com/arcgolabs/dbx/querydsl"
	"github.com/arcgolabs/dbx/repository"
)

func (s *SQLStore) EndpointHealth(ctx context.Context, key EndpointHealthKey) (*EndpointHealthRecord, bool, error) {
	key, err := normalizeEndpointHealthKey(key)
	if err != nil {
		return nil, false, err
	}
	row, err := s.endpointHealth.By(sqlEndpointHealthRows.Key).Get(ctx, key.String())
	if errors.Is(err, repository.ErrNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, wrapError(err, "get endpoint health metadata")
	}
	record, err := s.mapper.EndpointHealthRowToRecord(row)
	if err != nil {
		return nil, false, err
	}
	return record, true, nil
}

func (s *SQLStore) UpsertEndpointHealth(ctx context.Context, record EndpointHealthRecord) (*EndpointHealthRecord, error) {
	key, record, err := normalizeEndpointHealthRecord(record)
	if err != nil {
		return nil, err
	}
	now := metadataNow()
	existing, ok, err := s.EndpointHealth(ctx, key)
	if err != nil {
		return nil, err
	}
	if ok {
		record.ID = existing.ID
		record.CreatedAt = existing.CreatedAt
	}
	if record.CreatedAt.IsZero() {
		record.CreatedAt = now
	}
	record.UpdatedAt = now
	row, err := s.mapper.EndpointHealthRecordToRow(record)
	if err != nil {
		return nil, err
	}
	if record.ID != 0 {
		if err := s.updateEndpointHealthRow(ctx, row); err != nil {
			return nil, err
		}
		return &record, nil
	}
	if err := s.endpointHealth.Create(ctx, &row); err != nil {
		return nil, wrapError(err, "upsert endpoint health metadata")
	}
	record.ID = row.ID
	return &record, nil
}

func (s *SQLStore) PutEndpointHealthSnapshot(ctx context.Context, record EndpointHealthRecord) error {
	_, record, err := normalizeEndpointHealthRecord(record)
	if err != nil {
		return err
	}
	now := metadataNow()
	if record.CreatedAt.IsZero() {
		record.CreatedAt = now
	}
	record.UpdatedAt = now
	row, err := s.mapper.EndpointHealthRecordToRow(record)
	if err != nil {
		return err
	}
	return s.upsertEndpointHealthRow(ctx, row)
}

func (s *SQLStore) ListEndpointHealth(ctx context.Context, opts ...EndpointHealthListOption) (*collectionlist.List[EndpointHealthRecord], error) {
	options := endpointHealthListOptions(opts...)
	rows, err := repository.Query(s.endpointHealth).OrderBy(
		sqlEndpointHealthRows.UpdatedAt.Desc(),
		sqlEndpointHealthRows.ID.Desc(),
	).List(ctx)
	if err != nil {
		return nil, wrapError(err, "list endpoint health metadata")
	}
	records, err := mapRows(rows, s.mapper.EndpointHealthRowToRecord)
	if err != nil {
		return nil, err
	}
	filtered := collectionlist.NewList(records.Stream().Filter(func(record EndpointHealthRecord) bool {
		return options.Alias == "" || record.Alias == options.Alias
	}).ToSlice()...)
	if options.Limit > 0 {
		filtered = collectionlist.NewList(filtered.Stream().Limit(options.Limit).ToSlice()...)
	}
	return filtered, nil
}

func (s *SQLStore) upsertEndpointHealthRow(ctx context.Context, row endpointHealthRow) error {
	id, err := s.generatePullID(ctx)
	if err != nil {
		return err
	}
	row.ID = id
	assignments, err := s.endpointHealth.Mapper().InsertAssignmentsWithID(ctx, sqlEndpointHealthRows, &row, s.db.IDGenerator())
	if err != nil {
		return wrapError(err, "map endpoint health snapshot")
	}

	fields := sqlEndpointHealthRows
	query := querydsl.InsertInto(fields).ValuesList(assignments)
	query.OnConflict(fields.Key).DoUpdateSet(
		fields.Alias.SetExcluded(),
		fields.Registry.SetExcluded(),
		fields.Repository.SetExcluded(),
		fields.LatencyEWMA.SetExcluded(),
		fields.LatencySamples.SetExcluded(),
		fields.ConsecutiveFailures.SetExcluded(),
		fields.SuccessCount.SetExcluded(),
		fields.FailureCount.SetExcluded(),
		fields.ContentMismatchCount.SetExcluded(),
		fields.CooldownUntil.SetExcluded(),
		fields.DegradedUntil.SetExcluded(),
		fields.LastSuccessAt.SetExcluded(),
		fields.LastFailureAt.SetExcluded(),
		fields.LastProbeAt.SetExcluded(),
		fields.UpdatedAt.SetExcluded(),
	)
	if _, err := dbx.Exec(ctx, s.db, query); err != nil {
		return wrapError(err, "put endpoint health metadata")
	}
	return nil
}

func (s *SQLStore) updateEndpointHealthRow(ctx context.Context, row endpointHealthRow) error {
	return patchRowByKey(ctx, s.endpointHealth, sqlEndpointHealthRows.Key, row.Key, "upsert endpoint health metadata",
		sqlEndpointHealthRows.Alias.Set(row.Alias),
		sqlEndpointHealthRows.Registry.Set(row.Registry),
		sqlEndpointHealthRows.Repository.Set(row.Repository),
		sqlEndpointHealthRows.LatencyEWMA.Set(row.LatencyEWMA),
		sqlEndpointHealthRows.LatencySamples.Set(row.LatencySamples),
		sqlEndpointHealthRows.ConsecutiveFailures.Set(row.ConsecutiveFailures),
		sqlEndpointHealthRows.SuccessCount.Set(row.SuccessCount),
		sqlEndpointHealthRows.FailureCount.Set(row.FailureCount),
		sqlEndpointHealthRows.ContentMismatchCount.Set(row.ContentMismatchCount),
		sqlEndpointHealthRows.CooldownUntil.Set(row.CooldownUntil),
		sqlEndpointHealthRows.DegradedUntil.Set(row.DegradedUntil),
		sqlEndpointHealthRows.LastSuccessAt.Set(row.LastSuccessAt),
		sqlEndpointHealthRows.LastFailureAt.Set(row.LastFailureAt),
		sqlEndpointHealthRows.LastProbeAt.Set(row.LastProbeAt),
		sqlEndpointHealthRows.CreatedAt.Set(row.CreatedAt),
		sqlEndpointHealthRows.UpdatedAt.Set(row.UpdatedAt),
	)
}
