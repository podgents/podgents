package metrics

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// dnsQueryPlugin performs native RFC 1035 DNS queries without external DNS libraries.
type dnsQueryInstance struct {
	Labels     map[string]string `toml:"labels"`
	Domains    []string          `toml:"domains"`
	Servers    []string          `toml:"servers"`
	RecordType string            `toml:"record_type"`
	Port       int               `toml:"port"`
	Timeout    any               `toml:"timeout"`
	Network    string            `toml:"network"`

	timeout time.Duration
}

type dnsQueryPlugin struct {
	commonPluginConfig
	Instances []dnsQueryInstance `toml:"instances"`
}

func (p *dnsQueryPlugin) common() *commonPluginConfig { return &p.commonPluginConfig }

func buildDNSQueryPlugin(fileName string, raw []byte) (nativePlugin, error) {
	p := &dnsQueryPlugin{}
	if err := decodeCategraf(configFile{name: fileName, data: raw}, p); err != nil {
		return nil, err
	}
	for i := range p.Instances {
		inst := &p.Instances[i]
		if inst.RecordType == "" {
			inst.RecordType = "A"
		}
		if inst.Port <= 0 {
			inst.Port = 53
		}
		if inst.Network == "" {
			inst.Network = "udp"
		}
		d, err := parseDurationField(inst.Timeout, 2*time.Second)
		if err != nil {
			return nil, fmt.Errorf("Categraf %s: %w", fileName, err)
		}
		inst.timeout = d
	}
	return p, nil
}

func (p *dnsQueryPlugin) gather(out *sampleSink) error {
	for _, inst := range p.Instances {
		servers := inst.Servers
		if len(servers) == 0 {
			servers = []string{"8.8.8.8"}
		}
		qtype := dnsRecordTypeCode(inst.RecordType)
		for _, srv := range servers {
			addr := net.JoinHostPort(srv, strconv.Itoa(inst.Port))
			for _, domain := range inst.Domains {
				start := time.Now()
				rcode, err := queryDNSWire(inst.Network, addr, domain, qtype, inst.timeout)
				ms := float64(time.Since(start).Microseconds()) / 1000.0
				lbl := map[string]string{"domain": domain, "server": srv, "record_type": inst.RecordType}
				if err != nil {
					lbl["result"] = "error"
					out.add("dns_query_result_code", 2, lbl, inst.Labels)
					continue
				}
				lbl["result"] = "success"
				out.add("dns_query_result_code", 0, lbl, inst.Labels)
				out.add("dns_query_rcode_value", float64(rcode), lbl, inst.Labels)
				out.add("dns_query_query_time_ms", ms, lbl, inst.Labels)
			}
		}
	}
	return nil
}

func dnsRecordTypeCode(rt string) uint16 {
	switch strings.ToUpper(rt) {
	case "A":
		return 1
	case "NS":
		return 2
	case "CNAME":
		return 5
	case "SOA":
		return 6
	case "PTR":
		return 12
	case "MX":
		return 15
	case "TXT":
		return 16
	case "AAAA":
		return 28
	case "SRV":
		return 33
	default:
		return 1
	}
}

func queryDNSWire(network, addr, domain string, qtype uint16, timeout time.Duration) (int, error) {
	pkt := make([]byte, 12, 64)
	binary.BigEndian.PutUint16(pkt[0:2], 0x1234)
	binary.BigEndian.PutUint16(pkt[2:4], 0x0100)
	binary.BigEndian.PutUint16(pkt[4:6], 1)
	for _, part := range strings.Split(strings.TrimSuffix(domain, "."), ".") {
		if len(part) == 0 || len(part) > 63 {
			return 0, errors.New("invalid dns label")
		}
		pkt = append(pkt, byte(len(part)))
		pkt = append(pkt, part...)
	}
	pkt = append(pkt, 0)
	pkt = binary.BigEndian.AppendUint16(pkt, qtype)
	pkt = binary.BigEndian.AppendUint16(pkt, 1)

	conn, err := net.DialTimeout(network, addr, timeout)
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	if strings.HasPrefix(network, "tcp") {
		framed := make([]byte, 2+len(pkt))
		binary.BigEndian.PutUint16(framed[:2], uint16(len(pkt)))
		copy(framed[2:], pkt)
		if _, err := conn.Write(framed); err != nil {
			return 0, err
		}
		var lenBuf [2]byte
		if _, err := io.ReadFull(conn, lenBuf[:]); err != nil {
			return 0, err
		}
		respLen := int(binary.BigEndian.Uint16(lenBuf[:]))
		if respLen < 12 || respLen > 65535 {
			return 0, errors.New("invalid dns tcp response")
		}
		resp := make([]byte, respLen)
		if _, err := io.ReadFull(conn, resp); err != nil {
			return 0, err
		}
		return int(resp[3] & 0x0f), nil
	}
	if _, err := conn.Write(pkt); err != nil {
		return 0, err
	}
	var resp [512]byte
	n, err := conn.Read(resp[:])
	if err != nil || n < 12 {
		return 0, errors.New("invalid dns udp response")
	}
	return int(resp[3] & 0x0f), nil
}

// x509CertPlugin inspects TLS/PEM certificate expiration and validity.
type x509CertInstance struct {
	Labels             map[string]string `toml:"labels"`
	Targets            []string          `toml:"targets"`
	Sources            []string          `toml:"sources"`
	Timeout            any               `toml:"timeout"`
	ExcludeRootCerts   bool              `toml:"exclude_root_certs"`
	InsecureSkipVerify bool              `toml:"insecure_skip_verify"`
	ServerName         string            `toml:"server_name"`

	timeout time.Duration
}

type x509CertPlugin struct {
	commonPluginConfig
	Instances []x509CertInstance `toml:"instances"`
}

func (p *x509CertPlugin) common() *commonPluginConfig { return &p.commonPluginConfig }

func buildX509CertPlugin(fileName string, raw []byte) (nativePlugin, error) {
	p := &x509CertPlugin{}
	if err := decodeCategraf(configFile{name: fileName, data: raw}, p); err != nil {
		return nil, err
	}
	for i := range p.Instances {
		d, err := parseDurationField(p.Instances[i].Timeout, 5*time.Second)
		if err != nil {
			return nil, fmt.Errorf("Categraf %s: %w", fileName, err)
		}
		p.Instances[i].timeout = d
	}
	return p, nil
}

func (p *x509CertPlugin) gather(out *sampleSink) error {
	now := time.Now()
	for _, inst := range p.Instances {
		allTargets := append([]string(nil), inst.Targets...)
		allTargets = append(allTargets, inst.Sources...)
		for _, target := range allTargets {
			certs, err := fetchX509Certs(target, inst.ServerName, inst.timeout)
			if err != nil || len(certs) == 0 {
				continue
			}
			for _, cert := range certs {
				if inst.ExcludeRootCerts && cert.IsCA && cert.Subject.String() == cert.Issuer.String() {
					continue
				}
				lbl := map[string]string{
					"source":             target,
					"common_name":        cert.Subject.CommonName,
					"issuer_common_name": cert.Issuer.CommonName,
				}
				out.add("x509_cert_expiry", cert.NotAfter.Sub(now).Seconds(), lbl, inst.Labels)
				out.add("x509_cert_age", now.Sub(cert.NotBefore).Seconds(), lbl, inst.Labels)
				out.add("x509_cert_startdate", float64(cert.NotBefore.Unix()), lbl, inst.Labels)
				out.add("x509_cert_enddate", float64(cert.NotAfter.Unix()), lbl, inst.Labels)
				ver := 0.0
				if now.After(cert.NotAfter) || now.Before(cert.NotBefore) {
					ver = 1.0
				}
				out.add("x509_cert_verification_code", ver, lbl, inst.Labels)
			}
		}
	}
	return nil
}

func fetchX509Certs(target, serverName string, timeout time.Duration) ([]*x509.Certificate, error) {
	if strings.HasPrefix(target, "file://") {
		raw, err := os.ReadFile(strings.TrimPrefix(target, "file://"))
		if err != nil {
			return nil, err
		}
		var certs []*x509.Certificate
		for len(raw) > 0 {
			block, rest := pem.Decode(raw)
			if block == nil {
				break
			}
			raw = rest
			if c, err := x509.ParseCertificate(block.Bytes); err == nil {
				certs = append(certs, c)
			}
		}
		return certs, nil
	}
	u, err := url.Parse(target)
	if err != nil || u.Host == "" {
		return nil, errors.New("invalid x509 target")
	}
	hostPort := u.Host
	if _, _, err := net.SplitHostPort(hostPort); err != nil {
		hostPort = net.JoinHostPort(hostPort, "443")
	}
	sni := serverName
	if sni == "" {
		sni = u.Hostname()
	}
	dialer := &net.Dialer{Timeout: timeout}
	conn, err := tls.DialWithDialer(dialer, "tcp", hostPort, &tls.Config{ServerName: sni, InsecureSkipVerify: true})
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	return conn.ConnectionState().PeerCertificates, nil
}
