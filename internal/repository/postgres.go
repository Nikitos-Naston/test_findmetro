package repository

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"

	"metrofind/internal/domain"
	"metrofind/internal/pg"
)

var ErrNotFound = errors.New("not found")

type Postgres struct {
	db *pg.Pool
}

func New(db *pg.Pool) *Postgres {
	return &Postgres{db: db}
}

func (r *Postgres) Ping(ctx context.Context) error {
	return r.db.Ping(ctx)
}

func (r *Postgres) ListStations(ctx context.Context) ([]domain.Station, error) {
	result, err := r.db.Query(ctx, `SELECT id, name, line_name FROM stations ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("list stations: %w", err)
	}
	stations := make([]domain.Station, 0, len(result.Rows))
	for _, row := range result.Rows {
		if len(row) != 3 {
			return nil, errors.New("unexpected station row")
		}
		id, err := parseInt64(row[0])
		if err != nil {
			return nil, err
		}
		stations = append(stations, domain.Station{ID: id, Name: row[1], LineName: row[2]})
	}
	return stations, nil
}

// SyncStations upserts the service directory from the embedded metro graph.
// It makes every graph station available as a foreign key target in PostgreSQL.
func (r *Postgres) SyncStations(ctx context.Context, stations []domain.Station) error {
	return r.db.WithTx(ctx, func(conn *pg.Conn) error {
		for _, station := range stations {
			name := strings.TrimSpace(station.Name)
			lineName := strings.TrimSpace(station.LineName)
			if name == "" || lineName == "" {
				return errors.New("station directory contains an empty name or line")
			}
			query := `INSERT INTO stations (name, line_name) VALUES (` + pg.Quote(name) + `, ` + pg.Quote(lineName) + `)
				ON CONFLICT (name) DO UPDATE SET line_name = EXCLUDED.line_name`
			if _, err := conn.Query(ctx, query); err != nil {
				return fmt.Errorf("sync station %q: %w", name, err)
			}
		}
		return nil
	})
}

func (r *Postgres) FindCandidates(ctx context.Context, stationNames []string, lostDate string) ([]domain.FoundItem, error) {
	if _, err := time.Parse("2006-01-02", lostDate); err != nil {
		return nil, fmt.Errorf("parse lost date: %w", err)
	}
	if len(stationNames) == 0 {
		return []domain.FoundItem{}, nil
	}
	normalized := make([]string, 0, len(stationNames))
	for _, name := range stationNames {
		name = strings.TrimSpace(name)
		if name != "" {
			normalized = append(normalized, strings.ToLower(strings.ReplaceAll(name, "ё", "е")))
		}
	}
	if len(normalized) == 0 {
		return []domain.FoundItem{}, nil
	}
	query := foundItemSelect + `
		WHERE translate(lower(s.name), 'ё', 'е') = ANY(` + pg.QuoteArray(normalized) + `)
		  AND fi.status = 'stored'
		  AND fi.found_date BETWEEN ` + pg.Quote(lostDate) + `::date - INTERVAL '7 days' AND ` + pg.Quote(lostDate) + `::date + INTERVAL '7 days'
		ORDER BY fi.found_date DESC, fi.id DESC
		LIMIT 100`
	result, err := r.db.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("find candidates: %w", err)
	}
	return foundItemsFromRows(result.Rows)
}

func (r *Postgres) CreateLostRequest(ctx context.Context, req domain.SearchRequest, matches []domain.SearchResult) (string, error) {
	stationID, err := r.stationID(ctx, req.Station)
	if err != nil {
		return "", err
	}
	internalID, err := newUUID()
	if err != nil {
		return "", fmt.Errorf("generate internal request UUID: %w", err)
	}

	status := "new"
	if len(matches) > 0 {
		status = "matched"
	}

	for attempt := 0; attempt < 20; attempt++ {
		publicID, err := newPublicRequestID()
		if err != nil {
			return "", fmt.Errorf("generate public request ID: %w", err)
		}

		err = r.db.WithTx(ctx, func(conn *pg.Conn) error {
			insertRequest := `INSERT INTO lost_requests (id, public_id, description, lost_date, station_id, status) VALUES (` +
				pg.Quote(internalID) + `::uuid, ` + pg.Quote(publicID) + `, ` + pg.Quote(strings.TrimSpace(req.Description)) + `, ` + pg.Quote(req.LostDate) + `::date, ` +
				pg.Int(stationID) + `, ` + pg.Quote(status) + `)
				ON CONFLICT (public_id) DO NOTHING
				RETURNING public_id`
			created, err := conn.Query(ctx, insertRequest)
			if err != nil {
				return err
			}
			if len(created.Rows) == 0 {
				return errPublicRequestIDCollision
			}

			for index, match := range matches {
				insertMatch := `INSERT INTO request_matches (request_id, item_id, rank, score, confidence, reasons) VALUES (` +
					pg.Quote(internalID) + `::uuid, ` + pg.Int(match.Item.ID) + `, ` + pg.Int32(index+1) + `, ` +
					pg.Int32(match.Score) + `, ` + pg.Quote(match.Confidence) + `, ` + pg.QuoteArray(match.Reasons) + `)`
				if _, err := conn.Query(ctx, insertMatch); err != nil {
					return err
				}
			}
			return nil
		})
		if errors.Is(err, errPublicRequestIDCollision) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("store lost request: %w", err)
		}
		return publicID, nil
	}

	return "", errors.New("could not generate a unique public request ID")
}

func (r *Postgres) ListFoundItems(ctx context.Context, limit int) ([]domain.FoundItem, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	result, err := r.db.Query(ctx, foundItemSelect+` ORDER BY fi.found_date DESC, fi.id DESC LIMIT `+pg.Int32(limit))
	if err != nil {
		return nil, fmt.Errorf("list found items: %w", err)
	}
	return foundItemsFromRows(result.Rows)
}

func (r *Postgres) FindFoundItemByID(ctx context.Context, id int64) (domain.FoundItem, error) {
	if id <= 0 {
		return domain.FoundItem{}, ErrNotFound
	}
	return r.foundItemByID(ctx, id)
}

func (r *Postgres) CreateFoundItem(ctx context.Context, req domain.CreateFoundItemRequest) (domain.FoundItem, error) {
	if _, err := time.Parse("2006-01-02", req.FoundDate); err != nil {
		return domain.FoundItem{}, fmt.Errorf("parse found date: %w", err)
	}
	stationID, err := r.stationID(ctx, req.Station)
	if err != nil {
		return domain.FoundItem{}, err
	}
	query := `INSERT INTO found_items (found_date, station_id, location, category, color, brand, description, keywords, image_url)
		VALUES (` + pg.Quote(req.FoundDate) + `::date, ` + pg.Int(stationID) + `, ` + pg.Quote(strings.TrimSpace(req.Location)) + `, ` +
		pg.Quote(strings.TrimSpace(req.Category)) + `, ` + pg.Quote(strings.TrimSpace(req.Color)) + `, ` + pg.Quote(strings.TrimSpace(req.Brand)) + `, ` +
		pg.Quote(strings.TrimSpace(req.Description)) + `, ` + pg.QuoteArray(req.Keywords) + `, ` + pg.Quote(strings.TrimSpace(req.ImageURL)) + `) RETURNING id`
	result, err := r.db.Query(ctx, query)
	if err != nil {
		return domain.FoundItem{}, fmt.Errorf("create found item: %w", err)
	}
	if len(result.Rows) != 1 || len(result.Rows[0]) != 1 {
		return domain.FoundItem{}, errors.New("create found item: no id returned")
	}
	id, err := parseInt64(result.Rows[0][0])
	if err != nil {
		return domain.FoundItem{}, err
	}
	return r.foundItemByID(ctx, id)
}

func (r *Postgres) UpdateFoundItemStatus(ctx context.Context, id int64, status string) (domain.FoundItem, error) {
	result, err := r.db.Exec(ctx, `UPDATE found_items SET status = `+pg.Quote(status)+` WHERE id = `+pg.Int(id))
	if err != nil {
		return domain.FoundItem{}, fmt.Errorf("update found item: %w", err)
	}
	if result.CommandTag == "UPDATE 0" {
		return domain.FoundItem{}, ErrNotFound
	}
	return r.foundItemByID(ctx, id)
}

func (r *Postgres) ListRecentRequests(ctx context.Context, limit int) ([]domain.LostRequestSummary, error) {
	return r.ListRequests(ctx, limit, "")
}

func (r *Postgres) FindRequestByID(ctx context.Context, requestID string) ([]domain.LostRequestSummary, error) {
	return r.ListRequests(ctx, 1, requestID)
}

func (r *Postgres) UpdateLostRequest(ctx context.Context, requestID string, req domain.UpdateLostRequestRequest) (domain.LostRequestSummary, error) {
	requestID = strings.TrimSpace(requestID)
	response := strings.TrimSpace(req.OperatorResponse)
	query := `UPDATE lost_requests
		SET status = ` + pg.Quote(req.Status) + `,
			operator_response = ` + pg.Quote(response) + `,
			responded_at = now()
		WHERE public_id = ` + pg.Quote(requestID)
	result, err := r.db.Exec(ctx, query)
	if err != nil {
		return domain.LostRequestSummary{}, fmt.Errorf("update lost request: %w", err)
	}
	if result.CommandTag == "UPDATE 0" {
		return domain.LostRequestSummary{}, ErrNotFound
	}
	requests, err := r.FindRequestByID(ctx, requestID)
	if err != nil {
		return domain.LostRequestSummary{}, err
	}
	if len(requests) == 0 {
		return domain.LostRequestSummary{}, ErrNotFound
	}
	return requests[0], nil
}

func (r *Postgres) PublicRequestStatus(ctx context.Context, requestID string) (domain.PublicRequestStatus, error) {
	result, err := r.db.Query(ctx, `SELECT lr.public_id, lr.status, COALESCE(lr.operator_response, ''),
		COALESCE(to_char(lr.responded_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), '')
		FROM lost_requests lr
		WHERE lr.public_id = `+pg.Quote(strings.TrimSpace(requestID))+`
		LIMIT 1`)
	if err != nil {
		return domain.PublicRequestStatus{}, fmt.Errorf("get public request status: %w", err)
	}
	if len(result.Rows) == 0 || len(result.Rows[0]) != 4 {
		return domain.PublicRequestStatus{}, ErrNotFound
	}
	row := result.Rows[0]
	return domain.PublicRequestStatus{
		RequestID: row[0], Status: row[1], OperatorResponse: row[2], RespondedAt: row[3],
	}, nil
}

func (r *Postgres) ListRequests(ctx context.Context, limit int, requestID string) ([]domain.LostRequestSummary, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}

	where := ""
	requestID = strings.TrimSpace(requestID)
	if requestID != "" {
		where = ` WHERE lr.public_id = ` + pg.Quote(requestID)
	}

	query := `SELECT lr.public_id, lr.description, to_char(lr.lost_date, 'YYYY-MM-DD'), s.name, lr.status,
		COUNT(rm.item_id)::int AS matches_count,
		COALESCE(MAX(rm.score), 0)::int AS best_match_score,
		COALESCE(lr.operator_response, '') AS operator_response,
		COALESCE(to_char(lr.responded_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), '') AS responded_at,
		to_char(lr.created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"') AS created_at
		FROM lost_requests lr
		JOIN stations s ON s.id = lr.station_id
		LEFT JOIN request_matches rm ON rm.request_id = lr.id` + where + `
		GROUP BY lr.id, s.name
		ORDER BY lr.created_at DESC
		LIMIT ` + pg.Int32(limit)
	result, err := r.db.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("list requests: %w", err)
	}

	requests := make([]domain.LostRequestSummary, 0, len(result.Rows))
	ids := make([]string, 0, len(result.Rows))
	byID := make(map[string]int, len(result.Rows))
	for _, row := range result.Rows {
		if len(row) != 10 {
			return nil, errors.New("unexpected lost request row")
		}
		count, err := strconv.Atoi(row[5])
		if err != nil {
			return nil, fmt.Errorf("parse matches count: %w", err)
		}
		bestScore, err := strconv.Atoi(row[6])
		if err != nil {
			return nil, fmt.Errorf("parse best match score: %w", err)
		}
		byID[row[0]] = len(requests)
		ids = append(ids, row[0])
		requests = append(requests, domain.LostRequestSummary{
			ID: row[0], Description: row[1], LostDate: row[2], Station: row[3], Status: row[4],
			MatchesCount: count, BestMatchScore: bestScore, Matches: make([]domain.MatchCandidate, 0),
			OperatorResponse: row[7], RespondedAt: row[8], CreatedAt: row[9],
		})
	}
	if len(requests) == 0 {
		return requests, nil
	}

	matchQuery := `SELECT lr.public_id, rm.rank::int, rm.score::int, rm.confidence,
		array_to_string(rm.reasons, chr(31)), ` + foundItemFields + `
		FROM request_matches rm
		JOIN lost_requests lr ON lr.id = rm.request_id
		JOIN found_items fi ON fi.id = rm.item_id
		JOIN stations s ON s.id = fi.station_id
		WHERE lr.public_id = ANY(` + pg.QuoteArray(ids) + `)
		ORDER BY lr.public_id, rm.rank ASC`
	matchResult, err := r.db.Query(ctx, matchQuery)
	if err != nil {
		return nil, fmt.Errorf("list request matches: %w", err)
	}
	for _, row := range matchResult.Rows {
		if len(row) != 17 {
			return nil, errors.New("unexpected request match row")
		}
		requestIndex, ok := byID[row[0]]
		if !ok {
			return nil, errors.New("request match references an unloaded request")
		}
		rank, err := strconv.Atoi(row[1])
		if err != nil {
			return nil, fmt.Errorf("parse match rank: %w", err)
		}
		score, err := strconv.Atoi(row[2])
		if err != nil {
			return nil, fmt.Errorf("parse match score: %w", err)
		}
		item, err := foundItemFromRow(row[5:])
		if err != nil {
			return nil, err
		}
		reasons := make([]string, 0)
		if row[4] != "" {
			reasons = strings.Split(row[4], "\x1f")
		}
		requests[requestIndex].Matches = append(requests[requestIndex].Matches, domain.MatchCandidate{
			Rank: rank, Score: score, Confidence: row[3], Reasons: reasons, Item: item,
		})
	}
	return requests, nil
}

func (r *Postgres) stationID(ctx context.Context, name string) (int64, error) {
	result, err := r.db.Query(ctx, `SELECT id FROM stations WHERE translate(lower(name), 'ё', 'е') = translate(lower(`+pg.Quote(strings.TrimSpace(name))+`), 'ё', 'е') LIMIT 1`)
	if err != nil {
		return 0, fmt.Errorf("find station: %w", err)
	}
	if len(result.Rows) == 0 || len(result.Rows[0]) == 0 {
		return 0, ErrNotFound
	}
	return parseInt64(result.Rows[0][0])
}

func (r *Postgres) foundItemByID(ctx context.Context, id int64) (domain.FoundItem, error) {
	result, err := r.db.Query(ctx, foundItemSelect+` WHERE fi.id = `+pg.Int(id))
	if err != nil {
		return domain.FoundItem{}, fmt.Errorf("get found item: %w", err)
	}
	items, err := foundItemsFromRows(result.Rows)
	if err != nil {
		return domain.FoundItem{}, err
	}
	if len(items) == 0 {
		return domain.FoundItem{}, ErrNotFound
	}
	return items[0], nil
}

const foundItemFields = `fi.id, to_char(fi.found_date, 'YYYY-MM-DD'), s.name, fi.location, fi.category, fi.color,
	fi.brand, fi.description, array_to_string(fi.keywords, chr(31)), fi.status, fi.image_url,
	to_char(fi.created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')`

const foundItemSelect = `SELECT ` + foundItemFields + `
	FROM found_items fi
	JOIN stations s ON s.id = fi.station_id`

func foundItemsFromRows(rows [][]string) ([]domain.FoundItem, error) {
	items := make([]domain.FoundItem, 0, len(rows))
	for _, row := range rows {
		item, err := foundItemFromRow(row)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, nil
}

func foundItemFromRow(row []string) (domain.FoundItem, error) {
	if len(row) != 12 {
		return domain.FoundItem{}, errors.New("unexpected found item row")
	}
	id, err := parseInt64(row[0])
	if err != nil {
		return domain.FoundItem{}, err
	}
	keywords := make([]string, 0)
	if row[8] != "" {
		keywords = strings.Split(row[8], "\x1f")
	}
	return domain.FoundItem{
		ID: id, FoundDate: row[1], Station: row[2], Location: row[3], Category: row[4], Color: row[5],
		Brand: row[6], Description: row[7], Keywords: keywords, Status: row[9], ImageURL: row[10], CreatedAt: row[11],
	}, nil
}

func parseInt64(value string) (int64, error) {
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("parse integer %q: %w", value, err)
	}
	return parsed, nil
}

var errPublicRequestIDCollision = errors.New("public request ID collision")

func newUUID() (string, error) {
	bytes := make([]byte, 16)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	bytes[6] = (bytes[6] & 0x0f) | 0x40
	bytes[8] = (bytes[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		bytes[0:4], bytes[4:6], bytes[6:8], bytes[8:10], bytes[10:16]), nil
}

func newPublicRequestID() (string, error) {
	lengthOffset, err := rand.Int(rand.Reader, big.NewInt(6))
	if err != nil {
		return "", err
	}
	length := int(lengthOffset.Int64()) + 5

	var builder strings.Builder
	builder.Grow(length)
	first, err := rand.Int(rand.Reader, big.NewInt(9))
	if err != nil {
		return "", err
	}
	builder.WriteByte(byte('1' + first.Int64()))

	for i := 1; i < length; i++ {
		digit, err := rand.Int(rand.Reader, big.NewInt(10))
		if err != nil {
			return "", err
		}
		builder.WriteByte(byte('0' + digit.Int64()))
	}
	return builder.String(), nil
}
