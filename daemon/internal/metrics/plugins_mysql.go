package metrics

import (
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

// mysqlPlugin collects MySQL global status metrics over native wire protocol.
type mysqlInstance struct {
	Labels                   map[string]string `toml:"labels"`
	Address                  string            `toml:"address"`
	Username                 string            `toml:"username"`
	Password                 string            `toml:"password"`
	Parameters               string            `toml:"parameters"`
	ExtraStatusMetrics       bool              `toml:"extra_status_metrics"`
	ExtraInnoDBMetrics       bool              `toml:"extra_innodb_metrics"`
	DisableGlobalStatus      bool              `toml:"disable_global_status"`
	DisableGlobalVariables   bool              `toml:"disable_global_variables"`
	DisableInnoDBStatus      bool              `toml:"disable_innodb_status"`
	DisableSlaveStatus       bool              `toml:"disable_slave_status"`
	GatherProcessListByState bool              `toml:"gather_process_list_process_by_state"`
	GatherProcessListByUser  bool              `toml:"gather_process_list_process_by_user"`
	GatherSchemaSize         bool              `toml:"gather_schema_size"`
}

type mysqlPlugin struct {
	commonPluginConfig
	Instances []mysqlInstance `toml:"instances"`
}

func (p *mysqlPlugin) common() *commonPluginConfig { return &p.commonPluginConfig }

func buildMySQLPlugin(fileName string, raw []byte) (nativePlugin, error) {
	p := &mysqlPlugin{}
	if err := decodeCategraf(configFile{name: fileName, data: raw}, p); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *mysqlPlugin) gather(out *sampleSink) error {
	for _, inst := range p.Instances {
		if inst.Address == "" {
			continue
		}
		lbl := map[string]string{"server": inst.Address}
		stats, err := queryMySQLGlobalStatus(inst.Address, inst.Username, inst.Password, 4*time.Second)
		if err != nil {
			out.add("mysql_up", 0, lbl, inst.Labels)
			continue
		}
		out.add("mysql_up", 1, lbl, inst.Labels)
		if !inst.DisableGlobalStatus {
			for k, v := range stats {
				out.add("mysql_global_status_"+strings.ToLower(k), v, lbl, inst.Labels)
			}
		}
	}
	return nil
}

func queryMySQLGlobalStatus(addr, user, password string, timeout time.Duration) (map[string]float64, error) {
	conn, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))

	hs, seq, err := readMySQLPkt(conn)
	if err != nil || len(hs) < 20 || hs[0] != 10 {
		return nil, errors.New("invalid mysql handshake")
	}
	nullIdx := bytes.IndexByte(hs[1:], 0)
	if nullIdx < 0 || 1+nullIdx+1+4+8 >= len(hs) {
		return nil, errors.New("malformed mysql handshake")
	}
	pos := 1 + nullIdx + 1 + 4
	scramble := append([]byte(nil), hs[pos:pos+8]...)
	pos += 8 + 1 + 2 + 1 + 2 + 2 + 1 + 10
	if pos+12 <= len(hs) {
		scramble = append(scramble, hs[pos:pos+12]...)
	}

	var authResp []byte
	if password != "" && len(scramble) >= 20 {
		s1 := sha1.Sum([]byte(password))
		s2 := sha1.Sum(s1[:])
		h := sha1.New()
		h.Write(scramble[:20])
		h.Write(s2[:])
		stage := h.Sum(nil)
		authResp = make([]byte, len(s1))
		for i := range s1 {
			authResp[i] = s1[i] ^ stage[i]
		}
	}
	var resp bytes.Buffer
	clientFlags := uint32(0x00000200 | 0x00008000 | 0x00080000)
	_ = binary.Write(&resp, binary.LittleEndian, clientFlags)
	_ = binary.Write(&resp, binary.LittleEndian, uint32(16<<20))
	resp.WriteByte(45)
	resp.Write(make([]byte, 23))
	resp.WriteString(user)
	resp.WriteByte(0)
	resp.WriteByte(byte(len(authResp)))
	resp.Write(authResp)
	resp.WriteString("mysql_native_password\x00")
	if err := writeMySQLPkt(conn, seq+1, resp.Bytes()); err != nil {
		return nil, err
	}
	authReply, _, err := readMySQLPkt(conn)
	if err != nil || len(authReply) == 0 || authReply[0] != 0x00 {
		return nil, errors.New("mysql auth rejected")
	}

	if err := writeMySQLPkt(conn, 0, append([]byte{0x03}, []byte("SHOW GLOBAL STATUS")...)); err != nil {
		return nil, err
	}
	first, _, err := readMySQLPkt(conn)
	if err != nil || len(first) == 0 || first[0] == 0xff {
		return nil, errors.New("mysql query failed")
	}
	colCount := int(first[0])
	for i := 0; i < colCount; i++ {
		if _, _, err := readMySQLPkt(conn); err != nil {
			return nil, err
		}
	}
	if _, _, err := readMySQLPkt(conn); err != nil {
		return nil, err
	}
	out := make(map[string]float64, 64)
	for {
		row, _, err := readMySQLPkt(conn)
		if err != nil || len(row) == 0 || (row[0] == 0xfe && len(row) < 9) {
			break
		}
		k, next, ok := readMySQLLenStr(row, 0)
		if !ok {
			continue
		}
		v, _, ok := readMySQLLenStr(row, next)
		if !ok {
			continue
		}
		if num, err := strconv.ParseFloat(v, 64); err == nil {
			out[k] = num
		}
	}
	return out, nil
}

func readMySQLPkt(r io.Reader) ([]byte, byte, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, 0, err
	}
	length := int(hdr[0]) | int(hdr[1])<<8 | int(hdr[2])<<16
	body := make([]byte, length)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, 0, err
	}
	return body, hdr[3], nil
}

func writeMySQLPkt(w io.Writer, seq byte, payload []byte) error {
	n := len(payload)
	buf := make([]byte, 4+n)
	buf[0], buf[1], buf[2], buf[3] = byte(n), byte(n>>8), byte(n>>16), seq
	copy(buf[4:], payload)
	_, err := w.Write(buf)
	return err
}

func readMySQLLenStr(b []byte, pos int) (string, int, bool) {
	if pos >= len(b) || b[pos] == 0xfb {
		return "", pos + 1, false
	}
	var length int
	switch b[pos] {
	case 0xfc:
		if pos+3 > len(b) {
			return "", pos, false
		}
		length = int(binary.LittleEndian.Uint16(b[pos+1 : pos+3]))
		pos += 3
	case 0xfd:
		if pos+4 > len(b) {
			return "", pos, false
		}
		length = int(b[pos+1]) | int(b[pos+2])<<8 | int(b[pos+3])<<16
		pos += 4
	default:
		length = int(b[pos])
		pos++
	}
	if pos+length > len(b) {
		return "", pos, false
	}
	return string(b[pos : pos+length]), pos + length, true
}
