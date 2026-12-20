package routing

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Private connection data. Never serialize this type in an HTTP response.
// The routing compiler sees only Server.ID; no engine configuration is imported.
type profile struct {
	Address                                                                 string
	Port                                                                    uint16
	User, Encryption, Flow                                                  string
	Transport, Security, SNI, Fingerprint, PublicKey, ShortID, Spider, ALPN string
	Host, Path, Mode                                                        string
	Extra                                                                   json.RawMessage `json:"extra,omitempty"`
}
type candidate struct {
	Label   string
	Profile profile
}

const maxImport = 1 << 20

var invalidProfile = errors.New("проверьте параметры VLESS, транспорт и защиту соединения")
var unsupported = errors.New("неизвестный параметр или неподдерживаемый профиль, импорт отменён")
var uuidPattern = regexp.MustCompile("^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$")
var sidPattern = regexp.MustCompile("^([0-9a-fA-F]{2}){0,8}$")

func (p *profile) normalize() error {
	p.Address = strings.ToLower(p.Address)
	if a, e := netip.ParseAddr(p.Address); e == nil && a.Zone() == "" {
		p.Address = a.String()
	} else if !domain(p.Address) {
		return invalidProfile
	}
	if !uuidPattern.MatchString(p.User) || p.Port == 0 {
		return invalidProfile
	}
	p.User = strings.ToLower(p.User)
	if p.Encryption == "" {
		p.Encryption = "none"
	}
	if p.Encryption != "none" || p.Flow != "" && p.Flow != "xtls-rprx-vision" {
		return unsupported
	}
	switch p.Security {
	case "":
		p.Security = "none"
	case "none", "tls":
	case "reality":
		key, e := base64.RawURLEncoding.DecodeString(p.PublicKey)
		if e != nil || len(key) != 32 || p.SNI == "" || !sidPattern.MatchString(p.ShortID) {
			return invalidProfile
		}
	default:
		return unsupported
	}
	if p.Security != "reality" && (p.PublicKey != "" || p.ShortID != "" || p.Spider != "") {
		return invalidProfile
	}
	if p.Security == "none" && (p.SNI != "" || p.Fingerprint != "" || p.ALPN != "" || p.Flow != "") {
		return invalidProfile
	}
	switch p.Transport {
	case "", "tcp", "raw":
		p.Transport = "tcp"
		if p.Path != "" || p.Host != "" || p.Mode != "" || len(p.Extra) > 0 {
			return unsupported
		}
	case "xhttp":
		if p.Flow != "" {
			return unsupported
		}
		if p.Mode == "" {
			p.Mode = "auto"
		}
		switch p.Mode {
		case "auto", "packet-up", "stream-up", "stream-one":
		default:
			return unsupported
		}
		if len(p.Extra) > 0 {
			// Never forward arbitrary nested dialers, headers or routing instructions.
			var extra struct {
				Padding string `json:"xPaddingBytes,omitempty"`
				NoGRPC  bool   `json:"noGRPCHeader,omitempty"`
				NoSSE   bool   `json:"noSSEHeader,omitempty"`
			}
			if !bytes.HasPrefix(bytes.TrimSpace(p.Extra), []byte("{")) || decode(bytes.NewReader(p.Extra), &extra) != nil {
				return unsupported
			}
			p.Extra, _ = json.Marshal(extra)
		}
	default:
		return unsupported
	}
	for _, s := range []string{p.SNI, p.Host, p.Path, p.Fingerprint, p.ALPN, p.Spider} {
		if len(s) > 2048 || strings.ContainsAny(s, "\r\n\x00") || !utf8.ValidString(s) {
			return invalidProfile
		}
	}
	return nil
}

func parseLink(s string) (candidate, error) {
	u, e := url.Parse(s)
	if e != nil || u.Scheme != "vless" || u.User == nil || u.Path != "" && u.Path != "/" {
		return candidate{}, invalidProfile
	}
	if _, ok := u.User.Password(); ok {
		return candidate{}, invalidProfile
	}
	port, e := strconv.ParseUint(u.Port(), 10, 16)
	if e != nil {
		return candidate{}, invalidProfile
	}
	q, e := url.ParseQuery(u.RawQuery)
	if e != nil {
		return candidate{}, invalidProfile
	}
	for k, values := range q {
		if len(values) != 1 {
			return candidate{}, invalidProfile
		}
		switch k {
		case "type", "security", "encryption", "flow", "sni", "fp", "pbk", "sid", "spx", "alpn", "host", "path", "mode", "extra":
		case "headerType":
			if values[0] != "none" {
				return candidate{}, unsupported
			}
		default:
			return candidate{}, unsupported
		}
	}
	p := profile{Address: u.Hostname(), Port: uint16(port), User: u.User.Username(), Encryption: q.Get("encryption"), Flow: q.Get("flow"),
		Transport: q.Get("type"), Security: q.Get("security"), SNI: q.Get("sni"), Fingerprint: q.Get("fp"), PublicKey: q.Get("pbk"), ShortID: q.Get("sid"), Spider: q.Get("spx"), ALPN: q.Get("alpn"),
		Host: q.Get("host"), Path: q.Get("path"), Mode: q.Get("mode"), Extra: json.RawMessage(q.Get("extra"))}
	if len(p.Extra) == 0 {
		p.Extra = nil
	}
	err := p.normalize()
	return candidate{u.Fragment, p}, err
}

type xrayUser struct {
	ID, Encryption, Flow, Email string
	Level                       int
}
type xrayNode struct {
	Address string
	Port    uint16
	Users   []xrayUser
}
type xrayOutbound struct {
	Protocol, Tag  string
	Settings       struct{ VNext []xrayNode }
	StreamSettings struct {
		Network, Security string
		RealitySettings   *struct {
			ServerName, Fingerprint, PublicKey, Password, ShortID, SpiderX string
			Show                                                           bool
		}
		TLSSettings *struct {
			ServerName, Fingerprint string
			ALPN                    []string
			AllowInsecure           bool
		}
		XHTTPSettings *struct {
			Host, Path, Mode string
			Extra            json.RawMessage
		}
	}
	Mux *struct {
		Enabled     bool
		Concurrency int
	}
}

func parseOutbound(raw json.RawMessage) (candidate, error) {
	var o xrayOutbound
	if decode(bytes.NewReader(raw), &o) != nil || o.Protocol != "vless" || len(o.Settings.VNext) != 1 || o.Mux != nil && o.Mux.Enabled {
		return candidate{}, unsupported
	}
	n := o.Settings.VNext[0]
	if len(n.Users) != 1 {
		return candidate{}, unsupported
	}
	user, s := n.Users[0], o.StreamSettings
	p := profile{Address: n.Address, Port: n.Port, User: user.ID, Encryption: user.Encryption, Flow: user.Flow, Transport: s.Network, Security: s.Security}
	if r := s.RealitySettings; r != nil {
		if s.Security != "reality" || r.Password != "" && r.PublicKey != "" && r.Password != r.PublicKey {
			return candidate{}, unsupported
		}
		p.SNI, p.Fingerprint, p.PublicKey, p.ShortID, p.Spider = r.ServerName, r.Fingerprint, r.PublicKey, r.ShortID, r.SpiderX
		if p.PublicKey == "" {
			p.PublicKey = r.Password
		}
	}
	if t := s.TLSSettings; t != nil {
		if s.Security != "tls" || t.AllowInsecure {
			return candidate{}, unsupported
		}
		p.SNI, p.Fingerprint, p.ALPN = t.ServerName, t.Fingerprint, strings.Join(t.ALPN, ",")
	}
	if x := s.XHTTPSettings; x != nil {
		if s.Network != "xhttp" {
			return candidate{}, unsupported
		}
		p.Host, p.Path, p.Mode, p.Extra = x.Host, x.Path, x.Mode, x.Extra
	}
	if err := p.normalize(); err != nil {
		return candidate{}, err
	}
	return candidate{o.Tag, p}, nil
}

func parseProfiles(data []byte) ([]candidate, error) {
	if len(data) > maxImport {
		return nil, unsupported
	}
	data = bytes.TrimSpace(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")))
	if len(data) == 0 {
		return nil, invalidProfile
	}
	if data[0] != '[' && data[0] != '{' && !bytes.HasPrefix(data, []byte("vless://")) {
		var decoded []byte
		for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
			if b, e := enc.DecodeString(string(data)); e == nil {
				decoded = bytes.TrimSpace(b)
				break
			}
		}
		data = decoded
	}
	if len(data) == 0 || !utf8.Valid(data) {
		return nil, invalidProfile
	}
	var result []candidate
	if data[0] == '[' || data[0] == '{' {
		docs := []json.RawMessage{data}
		if data[0] == '[' && json.Unmarshal(data, &docs) != nil {
			return nil, unsupported
		}
		for _, doc := range docs {
			var wrapper struct {
				Remarks   string
				Outbounds []json.RawMessage
				Protocol  string
			}
			if json.Unmarshal(doc, &wrapper) != nil {
				return nil, unsupported
			}
			raws := wrapper.Outbounds
			if wrapper.Protocol != "" {
				raws = []json.RawMessage{doc}
			}
			before := len(result)
			for _, raw := range raws {
				var header struct{ Protocol string }
				if json.Unmarshal(raw, &header) != nil {
					return nil, unsupported
				}
				if header.Protocol == "freedom" || header.Protocol == "blackhole" || header.Protocol == "dns" {
					continue
				}
				c, e := parseOutbound(raw)
				if e != nil {
					return nil, e
				}
				if wrapper.Remarks != "" {
					c.Label = wrapper.Remarks
				}
				result = append(result, c)
			}
			if len(result) == before {
				return nil, unsupported
			}
		}
	} else {
		for i, line := range bytes.Split(data, []byte("\n")) {
			line = bytes.TrimSpace(line)
			if len(line) == 0 {
				continue
			}
			c, e := parseLink(string(line))
			if e != nil {
				return nil, fmt.Errorf("строка %d: %w", i+1, e)
			}
			result = append(result, c)
			if len(result) > 1000 {
				return nil, unsupported
			}
		}
	}
	if len(result) == 0 || len(result) > 1000 {
		return nil, unsupported
	}
	return result, nil
}
