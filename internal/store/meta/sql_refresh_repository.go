package meta

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	collectionlist "github.com/arcgolabs/collectionx/list"
	"github.com/arcgolabs/dbx/repository"
)

func (s *SQLStore) RefreshIntent(ctx context.Context, key RefreshIntentKey) (*RefreshIntentRecord, bool, error) {
	key, err := normalizeRefreshIntentKey(key)
	if err != nil {
		return nil, false, err
	}
	row, err := s.refreshIntents.By(sqlRefreshIntentRows.Key).Get(ctx, key.String())
	if errors.Is(err, repository.ErrNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, wrapError(err, "get refresh intent metadata")
	}
	record, err := s.mapper.RefreshIntentRowToRecord(row)
	if err != nil {
		return nil, false, err
	}
	return record, true, nil
}

func (s *SQLStore) QueueRefreshIntent(ctx context.Context, record RefreshIntentRecord, at time.Time, window time.Duration) (*RefreshIntentRecord, bool, error) {
	key, record, err := normalizeRefreshIntentRecord(record)
	if err != nil {
		return nil, false, err
	}
	if at.IsZero() {
		at = metadataNow()
	}
	now := at.UTC()
	record.Skipped = max(0, record.Skipped)
	if window <= 0 {
		window = 10 * time.Minute
	}

	existing, ok, err := s.RefreshIntent(ctx, key)
	if err != nil {
		return nil, false, err
	}
	if ok {
		updated, updateErr := s.updateExistingRefreshIntent(ctx, existing, now, record.Skipped+1)
		if !errors.Is(updateErr, ErrNotFound) {
			return updated, false, updateErr
		}
	}

	record.DueAt = now.Add(window)
	record.LastSeenAt = now
	record.CreatedAt = now
	record.UpdatedAt = now
	row, err := s.mapper.RefreshIntentRecordToRow(record)
	if err != nil {
		return nil, false, err
	}
	if err := s.refreshIntents.Create(ctx, &row); err != nil {
		return s.handleRefreshIntentCreateError(ctx, key, now, record.Skipped+1, err)
	}
	record.ID = row.ID
	return &record, true, nil
}

func (s *SQLStore) updateExistingRefreshIntent(
	ctx context.Context,
	record *RefreshIntentRecord,
	seenAt time.Time,
	occurrences int,
) (*RefreshIntentRecord, error) {
	if err := s.addRefreshIntentObservations(ctx, record.Key, seenAt, occurrences); err != nil {
		return nil, err
	}
	record.Skipped += occurrences
	record.LastSeenAt = maxTime(record.LastSeenAt, seenAt)
	record.UpdatedAt = maxTime(record.UpdatedAt, seenAt)
	return record, nil
}

func (s *SQLStore) handleRefreshIntentCreateError(
	ctx context.Context,
	key RefreshIntentKey,
	seenAt time.Time,
	occurrences int,
	createErr error,
) (*RefreshIntentRecord, bool, error) {
	existing, ok, lookupErr := s.RefreshIntent(ctx, key)
	if lookupErr == nil && ok {
		updated, err := s.updateExistingRefreshIntent(ctx, existing, seenAt, occurrences)
		return updated, false, err
	}
	return nil, false, wrapError(createErr, "queue refresh intent metadata")
}

func (s *SQLStore) ConsumeDueRefreshIntents(ctx context.Context, at time.Time, limit int) (*collectionlist.List[RefreshIntentRecord], error) {
	if at.IsZero() {
		at = metadataNow()
	}
	query := repository.Query(s.refreshIntents).
		Where(sqlRefreshIntentRows.DueAt.Le(unixNano(at))).
		OrderBy(sqlRefreshIntentRows.DueAt.Asc(), sqlRefreshIntentRows.ID.Asc())
	if limit > 0 {
		query = query.Limit(limit)
	}
	rows, err := query.List(ctx)
	if err != nil {
		return nil, wrapError(err, "list due refresh intents metadata")
	}

	records := collectionlist.NewListWithCapacity[RefreshIntentRecord](rows.Len())
	rows.Range(func(_ int, row refreshIntentRow) bool {
		record, mapErr := s.mapper.RefreshIntentRowToRecord(row)
		if mapErr != nil {
			err = mapErr
			return false
		}
		claimed, claimErr := s.deleteRefreshIntentByKey(ctx, record.Key)
		if claimErr != nil {
			err = claimErr
			return false
		}
		if claimed {
			records.Add(*record)
		}
		return true
	})
	if err != nil {
		return nil, err
	}
	return records, nil
}

func (s *SQLStore) addRefreshIntentObservations(ctx context.Context, key string, at time.Time, count int) error {
	dialect := s.db.Dialect()
	bind := dialect.BindVar
	statement := fmt.Sprintf(
		"UPDATE meta_refresh_intents SET skipped = skipped + %s, "+
			"last_seen_at = CASE WHEN last_seen_at < %s THEN %s ELSE last_seen_at END, "+
			"updated_at = CASE WHEN updated_at < %s THEN %s ELSE updated_at END WHERE %s = %s",
		bind(1), bind(2), bind(3), bind(4), bind(5), dialect.QuoteIdent("key"), bind(6),
	)
	seen := unixNano(at)
	result, err := s.db.ExecContext(ctx, statement, count, seen, seen, seen, seen, key)
	if err != nil {
		return wrapError(err, "update refresh intent observations")
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return wrapError(err, "count updated refresh intents")
	}
	if affected == 0 {
		return wrapError(ErrNotFound, "update refresh intent observations")
	}
	return nil
}

func (s *SQLStore) deleteRefreshIntentByKey(ctx context.Context, key string) (bool, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return false, nil
	}
	_, err := s.refreshIntents.By(sqlRefreshIntentRows.Key).Delete(ctx, key)
	if errors.Is(err, repository.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, wrapError(err, "claim refresh intent metadata")
	}
	return true, nil
}

func normalizeRefreshIntentRecord(record RefreshIntentRecord) (RefreshIntentKey, RefreshIntentRecord, error) {
	key, err := normalizeRefreshIntentKey(RefreshIntentKey{
		Ecosystem:  record.Ecosystem,
		Kind:       record.Kind,
		Alias:      record.Alias,
		Repository: record.Repository,
		Reference:  record.Reference,
		Accept:     record.Accept,
	})
	if err != nil {
		return RefreshIntentKey{}, RefreshIntentRecord{}, err
	}
	record.Key = key.String()
	record.Ecosystem = key.Ecosystem
	record.Kind = key.Kind
	record.Alias = key.Alias
	record.Repository = key.Repository
	record.Reference = key.Reference
	record.Accept = key.Accept
	if record.Skipped < 0 {
		record.Skipped = 0
	}
	return key, record, nil
}

func normalizeRefreshIntentKey(key RefreshIntentKey) (RefreshIntentKey, error) {
	ecosystemName, err := required("ecosystem", string(key.Ecosystem))
	if err != nil {
		return RefreshIntentKey{}, err
	}
	alias, err := required("alias", key.Alias)
	if err != nil {
		return RefreshIntentKey{}, err
	}
	repositoryName, err := required("repository", key.Repository)
	if err != nil {
		return RefreshIntentKey{}, err
	}
	reference, err := required("reference", key.Reference)
	if err != nil {
		return RefreshIntentKey{}, err
	}
	return RefreshIntentKey{
		Ecosystem:  RefreshIntentEcosystem(ecosystemName),
		Kind:       RefreshIntentKind(strings.TrimSpace(string(key.Kind))),
		Alias:      alias,
		Repository: repositoryName,
		Reference:  reference,
		Accept:     strings.TrimSpace(key.Accept),
	}, nil
}
