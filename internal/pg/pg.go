// Package pg implements the small PostgreSQL client needed by the demo service.
// It uses PostgreSQL's simple-query protocol and is intentionally dependency-free.
package pg

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

var ErrNoRows = errors.New("postgres: no rows")

type Config struct {
	Host     string
	Port     string
	Database string
	User     string
	Password string
	MaxConns int
}

func ParseConfig(databaseURL string) (Config, error) {
	u, err := url.Parse(databaseURL)
	if err != nil {
		return Config{}, fmt.Errorf("parse DATABASE_URL: %w", err)
	}
	if u.Scheme != "postgres" && u.Scheme != "postgresql" {
		return Config{}, errors.New("DATABASE_URL must use postgres:// or postgresql://")
	}
	password, _ := u.User.Password()
	cfg := Config{
		Host:     u.Hostname(),
		Port:     u.Port(),
		Database: strings.TrimPrefix(u.EscapedPath(), "/"),
		User:     u.User.Username(),
		Password: password,
		MaxConns: 4,
	}
	if cfg.Host == "" {
		cfg.Host = "127.0.0.1"
	}
	if cfg.Port == "" {
		cfg.Port = "5432"
	}
	if cfg.Database == "" || cfg.User == "" {
		return Config{}, errors.New("DATABASE_URL must contain database and user")
	}
	return cfg, nil
}

type Pool struct {
	cfg    Config
	conns  chan *Conn
	closed bool
	mu     sync.Mutex
}

func Connect(ctx context.Context, cfg Config) (*Pool, error) {
	if cfg.MaxConns < 1 {
		cfg.MaxConns = 1
	}
	pool := &Pool{cfg: cfg, conns: make(chan *Conn, cfg.MaxConns)}
	for i := 0; i < cfg.MaxConns; i++ {
		conn, err := open(ctx, cfg)
		if err != nil {
			pool.Close()
			return nil, err
		}
		pool.conns <- conn
	}
	return pool, nil
}

func (p *Pool) Close() {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	p.mu.Unlock()

	for {
		select {
		case conn := <-p.conns:
			_ = conn.Close()
		default:
			return
		}
	}
}

func (p *Pool) Ping(ctx context.Context) error {
	_, err := p.Query(ctx, "SELECT 1")
	return err
}

func (p *Pool) Exec(ctx context.Context, sql string) (Result, error) {
	return p.Query(ctx, sql)
}

func (p *Pool) Query(ctx context.Context, sql string) (Result, error) {
	return p.withConn(ctx, func(conn *Conn) (Result, error) {
		return conn.Query(ctx, sql)
	})
}

func (p *Pool) WithTx(ctx context.Context, fn func(*Conn) error) error {
	_, err := p.withConn(ctx, func(conn *Conn) (Result, error) {
		if _, err := conn.Query(ctx, "BEGIN"); err != nil {
			return Result{}, err
		}
		if err := fn(conn); err != nil {
			_, _ = conn.Query(context.Background(), "ROLLBACK")
			return Result{}, err
		}
		if _, err := conn.Query(ctx, "COMMIT"); err != nil {
			return Result{}, err
		}
		return Result{}, nil
	})
	return err
}

func (p *Pool) withConn(ctx context.Context, fn func(*Conn) (Result, error)) (Result, error) {
	p.mu.Lock()
	isClosed := p.closed
	p.mu.Unlock()
	if isClosed {
		return Result{}, errors.New("postgres pool is closed")
	}

	select {
	case <-ctx.Done():
		return Result{}, ctx.Err()
	case conn, ok := <-p.conns:
		if !ok {
			return Result{}, errors.New("postgres pool is closed")
		}
		result, err := fn(conn)
		if err != nil {
			if isTransportError(err) {
				_ = conn.Close()
				// Recreate a broken TCP connection before returning it to the pool.
				newCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				newConn, newErr := open(newCtx, p.cfg)
				cancel()
				if newErr == nil {
					p.returnConn(newConn)
				}
			} else {
				p.returnConn(conn)
			}
			return result, err
		}
		p.returnConn(conn)
		return result, nil
	}
}

func (p *Pool) returnConn(conn *Conn) {
	p.mu.Lock()
	closed := p.closed
	p.mu.Unlock()
	if closed {
		_ = conn.Close()
		return
	}
	p.conns <- conn
}

func isTransportError(err error) bool {
	if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr)
}

type Conn struct {
	raw net.Conn
}

type Result struct {
	Columns    []string
	Rows       [][]string
	CommandTag string
}

func open(ctx context.Context, cfg Config) (*Conn, error) {
	dialer := net.Dialer{Timeout: 4 * time.Second}
	raw, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(cfg.Host, cfg.Port))
	if err != nil {
		return nil, fmt.Errorf("dial PostgreSQL: %w", err)
	}
	conn := &Conn{raw: raw}
	if err := conn.startup(ctx, cfg); err != nil {
		_ = raw.Close()
		return nil, err
	}
	return conn, nil
}

func (c *Conn) Close() error { return c.raw.Close() }

func (c *Conn) startup(ctx context.Context, cfg Config) error {
	var body bytes.Buffer
	writeCString(&body, "user")
	writeCString(&body, cfg.User)
	writeCString(&body, "database")
	writeCString(&body, cfg.Database)
	writeCString(&body, "client_encoding")
	writeCString(&body, "UTF8")
	writeCString(&body, "DateStyle")
	writeCString(&body, "ISO")
	writeCString(&body, "TimeZone")
	writeCString(&body, "UTC")
	writeCString(&body, "standard_conforming_strings")
	writeCString(&body, "on")
	body.WriteByte(0)

	packet := make([]byte, 8+body.Len())
	binary.BigEndian.PutUint32(packet[0:4], uint32(len(packet)))
	binary.BigEndian.PutUint32(packet[4:8], 196608)
	copy(packet[8:], body.Bytes())
	if err := c.writeRaw(ctx, packet); err != nil {
		return err
	}

	for {
		typ, payload, err := c.readMessage(ctx)
		if err != nil {
			return err
		}
		switch typ {
		case 'R':
			if len(payload) < 4 {
				return errors.New("invalid authentication request")
			}
			authType := binary.BigEndian.Uint32(payload[:4])
			switch authType {
			case 0: // AuthenticationOk
			case 3: // Clear-text password; useful for local non-production environments.
				if err := c.writeMessage(ctx, 'p', append([]byte(cfg.Password), 0)); err != nil {
					return err
				}
			default:
				return fmt.Errorf("unsupported PostgreSQL authentication method %d; use Docker Compose trust auth for this demo", authType)
			}
		case 'E':
			return parseError(payload)
		case 'Z':
			return nil
		}
	}
}

func (c *Conn) Query(ctx context.Context, sql string) (Result, error) {
	if strings.IndexByte(sql, 0) >= 0 {
		return Result{}, errors.New("SQL query contains NUL byte")
	}
	if err := c.writeMessage(ctx, 'Q', append([]byte(sql), 0)); err != nil {
		return Result{}, err
	}
	result := Result{}
	for {
		typ, payload, err := c.readMessage(ctx)
		if err != nil {
			return Result{}, err
		}
		switch typ {
		case 'T':
			columns, err := parseRowDescription(payload)
			if err != nil {
				return Result{}, err
			}
			result.Columns = columns
		case 'D':
			row, err := parseDataRow(payload)
			if err != nil {
				return Result{}, err
			}
			result.Rows = append(result.Rows, row)
		case 'C':
			result.CommandTag = readCString(payload)
		case 'I':
			result.CommandTag = "EMPTY"
		case 'N':
			// NoticeResponse: non-fatal and intentionally ignored in this demo.
		case 'E':
			return Result{}, parseError(payload)
		case 'Z':
			return result, nil
		}
	}
}

func (c *Conn) writeRaw(ctx context.Context, payload []byte) error {
	if err := setDeadline(c.raw, ctx); err != nil {
		return err
	}
	_, err := c.raw.Write(payload)
	return err
}

func (c *Conn) writeMessage(ctx context.Context, typ byte, payload []byte) error {
	packet := make([]byte, 5+len(payload))
	packet[0] = typ
	binary.BigEndian.PutUint32(packet[1:5], uint32(4+len(payload)))
	copy(packet[5:], payload)
	return c.writeRaw(ctx, packet)
}

func (c *Conn) readMessage(ctx context.Context) (byte, []byte, error) {
	if err := setDeadline(c.raw, ctx); err != nil {
		return 0, nil, err
	}
	header := make([]byte, 5)
	if _, err := io.ReadFull(c.raw, header); err != nil {
		return 0, nil, err
	}
	length := int(binary.BigEndian.Uint32(header[1:5]))
	if length < 4 || length > 64<<20 {
		return 0, nil, fmt.Errorf("invalid PostgreSQL message length: %d", length)
	}
	payload := make([]byte, length-4)
	if _, err := io.ReadFull(c.raw, payload); err != nil {
		return 0, nil, err
	}
	return header[0], payload, nil
}

func setDeadline(conn net.Conn, ctx context.Context) error {
	if deadline, ok := ctx.Deadline(); ok {
		return conn.SetDeadline(deadline)
	}
	return conn.SetDeadline(time.Now().Add(15 * time.Second))
}

func parseRowDescription(payload []byte) ([]string, error) {
	if len(payload) < 2 {
		return nil, errors.New("invalid row description")
	}
	count := int(binary.BigEndian.Uint16(payload[:2]))
	offset := 2
	columns := make([]string, 0, count)
	for i := 0; i < count; i++ {
		end := bytes.IndexByte(payload[offset:], 0)
		if end < 0 {
			return nil, errors.New("invalid row description field name")
		}
		columns = append(columns, string(payload[offset:offset+end]))
		offset += end + 1
		if len(payload) < offset+18 {
			return nil, errors.New("invalid row description metadata")
		}
		offset += 18
	}
	return columns, nil
}

func parseDataRow(payload []byte) ([]string, error) {
	if len(payload) < 2 {
		return nil, errors.New("invalid data row")
	}
	count := int(binary.BigEndian.Uint16(payload[:2]))
	offset := 2
	row := make([]string, count)
	for i := 0; i < count; i++ {
		if len(payload) < offset+4 {
			return nil, errors.New("invalid data row field length")
		}
		length := int(int32(binary.BigEndian.Uint32(payload[offset : offset+4])))
		offset += 4
		if length == -1 {
			row[i] = ""
			continue
		}
		if length < 0 || len(payload) < offset+length {
			return nil, errors.New("invalid data row field")
		}
		row[i] = string(payload[offset : offset+length])
		offset += length
	}
	return row, nil
}

func parseError(payload []byte) error {
	fields := map[byte]string{}
	for offset := 0; offset < len(payload) && payload[offset] != 0; {
		code := payload[offset]
		offset++
		end := bytes.IndexByte(payload[offset:], 0)
		if end < 0 {
			break
		}
		fields[code] = string(payload[offset : offset+end])
		offset += end + 1
	}
	message := fields['M']
	if message == "" {
		message = "unknown PostgreSQL error"
	}
	if code := fields['C']; code != "" {
		return fmt.Errorf("postgres %s: %s", code, message)
	}
	return errors.New(message)
}

func writeCString(buf *bytes.Buffer, value string) {
	buf.WriteString(value)
	buf.WriteByte(0)
}

func readCString(payload []byte) string {
	if index := bytes.IndexByte(payload, 0); index >= 0 {
		return string(payload[:index])
	}
	return string(payload)
}

func Quote(value string) string {
	value = strings.ReplaceAll(value, "\x00", "")
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

func QuoteArray(values []string) string {
	if len(values) == 0 {
		return "ARRAY[]::text[]"
	}
	parts := make([]string, 0, len(values))
	for _, value := range values {
		parts = append(parts, Quote(value))
	}
	return "ARRAY[" + strings.Join(parts, ",") + "]::text[]"
}

func Int(value int64) string { return strconv.FormatInt(value, 10) }
func Int32(value int) string { return strconv.Itoa(value) }
