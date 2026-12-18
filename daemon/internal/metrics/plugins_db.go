package metrics

import (
	"bytes"
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// postgresqlPlugin collects PostgreSQL pg_stat_database metrics over wire v3.
type postgresqlInstance struct {
	Labels             map[string]string `toml:"labels"`
	Address            string            `toml:"address"`
	OutputAddress      string            `toml:"outputaddress"`
	Databases          []string          `toml:"databases"`
	IgnoredDatabases   []string          `toml:"ignored_databases"`
	MaxLifetime        any               `toml:"max_lifetime"`
	PreparedStatements bool              `toml:"prepared_statements"`
}

type postgresqlPlugin struct {
	commonPluginConfig
	Instances []postgresqlInstance `toml:"instances"`
}

func (p *postgresqlPlugin) common() *commonPluginConfig { return &p.commonPluginConfig }

func buildPostgreSQLPlugin(fileName string, raw []byte) (nativePlugin, error) {
	p := &postgresqlPlugin{}
	if err := decodeCategraf(configFile{name: fileName, data: raw}, p); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *postgresqlPlugin) gather(out *sampleSink) error {
	for _, inst := range p.Instances {
		if inst.Address == "" {
			continue
		}
		serverLbl := inst.OutputAddress
		if serverLbl == "" {
			serverLbl = sanitizeDSNLabel(inst.Address)
		}
		baseLbl := map[string]string{"server": serverLbl}
		rows, err := queryPGStats(inst.Address, 4*time.Second)
		if err != nil {
			out.add("postgresql_up", 0, baseLbl, inst.Labels)
			continue
		}
		out.add("postgresql_up", 1, baseLbl, inst.Labels)
		allowDB := sliceToSet(inst.Databases)
		ignoreDB := sliceToSet(inst.IgnoredDatabases)
		cols := []string{"numbackends", "xact_commit", "xact_rollback", "blks_read", "blks_hit", "tup_returned", "tup_fetched", "tup_inserted", "tup_updated", "tup_deleted", "deadlocks"}
		for _, row := range rows {
			if len(row) < len(cols)+1 {
				continue
			}
			db := row[0]
			if len(allowDB) > 0 && !allowDB[db] {
				continue
			}
			if ignoreDB[db] {
				continue
			}
			dbLbl := map[string]string{"server": serverLbl, "db": db}
			for idx, col := range cols {
				if val, err := strconv.ParseFloat(row[idx+1], 64); err == nil {
					out.add("postgresql_"+col, val, dbLbl, inst.Labels)
				}
			}
		}
	}
	return nil
}

func sanitizeDSNLabel(dsn string) string {
	if u, err := url.Parse(dsn); err == nil && u.Host != "" {
		return u.Host
	}
	return "postgres"
}

func queryPGStats(dsn string, timeout time.Duration) ([][]string, error) {
	u, err := url.Parse(dsn)
	if err != nil || u.Host == "" {
		return nil, errors.New("invalid postgres DSN")
	}
	hostPort := u.Host
	if _, _, err := net.SplitHostPort(hostPort); err != nil {
		hostPort = net.JoinHostPort(hostPort, "5432")
	}
	user := "postgres"
	password := ""
	if u.User != nil {
		if u.User.Username() != "" {
			user = u.User.Username()
		}
		password, _ = u.User.Password()
	}
	dbName := strings.TrimPrefix(u.Path, "/")
	if dbName == "" {
		dbName = "postgres"
	}

	conn, err := net.DialTimeout("tcp", hostPort, timeout)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))

	var body bytes.Buffer
	_ = binary.Write(&body, binary.BigEndian, uint32(196608))
	body.WriteString("user\x00" + user + "\x00database\x00" + dbName + "\x00\x00")
	pkt := make([]byte, 4+body.Len())
	binary.BigEndian.PutUint32(pkt[:4], uint32(len(pkt)))
	copy(pkt[4:], body.Bytes())
	if _, err := conn.Write(pkt); err != nil {
		return nil, err
	}

	for {
		msgType, payload, err := readPGMsg(conn)
		if err != nil {
			return nil, err
		}
		switch msgType {
		case 'R':
			if len(payload) < 4 {
				return nil, errors.New("short pg auth message")
			}
			authType := binary.BigEndian.Uint32(payload[:4])
			switch authType {
			case 0:
			case 3:
				if err := writePGMsg(conn, 'p', append([]byte(password), 0)); err != nil {
					return nil, err
				}
			case 5:
				if len(payload) < 8 {
					return nil, errors.New("missing pg md5 salt")
				}
				inner := md5.Sum([]byte(password + user))
				outer := md5.Sum(append([]byte(hex.EncodeToString(inner[:])), payload[4:8]...))
				resp := "md5" + hex.EncodeToString(outer[:])
				if err := writePGMsg(conn, 'p', append([]byte(resp), 0)); err != nil {
					return nil, err
				}
			default:
				return nil, fmt.Errorf("unsupported pg auth method %d", authType)
			}
		case 'Z':
			goto ready
		case 'E':
			return nil, errors.New("postgres error during startup")
		}
	}

ready:
	query := "SELECT datname, numbackends, xact_commit, xact_rollback, blks_read, blks_hit, tup_returned, tup_fetched, tup_inserted, tup_updated, tup_deleted, deadlocks FROM pg_stat_database WHERE datname IS NOT NULL\x00"
	if err := writePGMsg(conn, 'Q', []byte(query)); err != nil {
		return nil, err
	}
	var rows [][]string
	for {
		msgType, payload, err := readPGMsg(conn)
		if err != nil {
			return nil, err
		}
		switch msgType {
		case 'D':
			if len(payload) < 2 {
				continue
			}
			nCols := int(binary.BigEndian.Uint16(payload[:2]))
			pos := 2
			row := make([]string, 0, nCols)
			for i := 0; i < nCols && pos+4 <= len(payload); i++ {
				colLen := int(int32(binary.BigEndian.Uint32(payload[pos : pos+4])))
				pos += 4
				if colLen < 0 || pos+colLen > len(payload) {
					row = append(row, "")
					continue
				}
				row = append(row, string(payload[pos:pos+colLen]))
				pos += colLen
			}
			rows = append(rows, row)
		case 'Z':
			_ = writePGMsg(conn, 'X', nil)
			return rows, nil
		case 'E':
			return nil, errors.New("postgres query failed")
		}
	}
}

func readPGMsg(r io.Reader) (byte, []byte, error) {
	var hdr [5]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, nil, err
	}
	length := int(binary.BigEndian.Uint32(hdr[1:5])) - 4
	if length < 0 || length > 4<<20 {
		return 0, nil, errors.New("invalid pg message length")
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, nil, err
	}
	return hdr[0], payload, nil
}

func writePGMsg(w io.Writer, msgType byte, payload []byte) error {
	buf := make([]byte, 5+len(payload))
	buf[0] = msgType
	binary.BigEndian.PutUint32(buf[1:5], uint32(4+len(payload)))
	copy(buf[5:], payload)
	_, err := w.Write(buf)
	return err
}
