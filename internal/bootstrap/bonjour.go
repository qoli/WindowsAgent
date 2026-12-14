package bootstrap

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	dns "golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/ipv4"
)

const Service = "_windowsagent._tcp.local."
const metaService = "_services._dns-sd._udp.local."

var group = &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: 5353}

type LAN struct {
	IP        netip.Addr
	Interface net.Interface
	Prefix    netip.Prefix
}

func Interfaces() ([]LAN, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []LAN
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			return nil, err
		}
		for _, addr := range addrs {
			prefix, err := netip.ParsePrefix(addr.String())
			if err == nil && prefix.Addr().Is4() && prefix.Addr().IsPrivate() {
				out = append(out, LAN{prefix.Addr(), iface, prefix.Masked()})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].IP.Less(out[j].IP) })
	return out, nil
}

// A discovery record is a hint. Never accept the certificate pin, a URL,
// a command, or a checkout location from an unauthenticated multicast peer.
type Candidate struct {
	ID      string `json:"id"`
	Address string `json:"address"`
	Expires int64  `json:"expires"`
}

func (t Ticket) Candidate() Candidate { return Candidate{t.Pin[:12], t.Address, t.Expires} }

func (c Candidate) names() (dns.Name, dns.Name) {
	return dns.MustNewName("WindowsAgent-" + c.ID + "." + Service), dns.MustNewName("wa-" + c.ID + ".local.")
}

func (c Candidate) announce(ttl uint32, q *dns.Message) ([]byte, error) {
	inst, host := c.names()
	addr := netip.MustParseAddrPort(c.Address)
	typ := dns.MustNewName(Service)
	m := dns.Message{Header: dns.Header{Response: true, Authoritative: true}}
	unique := dns.Class(0x8001)
	if q != nil { // Legacy unicast replies retain the question and ID.
		m.ID = q.ID
		m.Questions = q.Questions
		unique = dns.ClassINET
		ttl = 10
	}
	entry := func(n dns.Name, t dns.Type, class dns.Class, body dns.ResourceBody) dns.Resource {
		return dns.Resource{Header: dns.ResourceHeader{Name: n, Type: t, Class: class, TTL: ttl}, Body: body}
	}
	m.Answers = []dns.Resource{
		entry(typ, dns.TypePTR, dns.ClassINET, &dns.PTRResource{PTR: inst}),
		entry(inst, dns.TypeSRV, unique, &dns.SRVResource{Port: addr.Port(), Target: host}),
		entry(inst, dns.TypeTXT, unique, &dns.TXTResource{TXT: []string{"v=1", "expires=" + strconv.FormatInt(c.Expires, 10)}}),
		entry(host, dns.TypeA, unique, &dns.AResource{A: addr.Addr().As4()}),
	}
	return m.Pack()
}

func (c Candidate) answers(q dns.Message) bool {
	if q.Response || q.Truncated || q.OpCode != 0 || q.RCode != dns.RCodeSuccess || len(q.Questions) > 8 {
		return false
	}
	inst, host := c.names()
	for _, v := range q.Questions {
		if v.Class&0x7fff != dns.ClassINET {
			continue
		}
		name := strings.ToLower(v.Name.String())
		switch name {
		case Service, metaService:
			if v.Type == dns.TypePTR || v.Type == dns.TypeALL {
				return true
			}
		case strings.ToLower(inst.String()):
			if v.Type == dns.TypeSRV || v.Type == dns.TypeTXT || v.Type == dns.TypeALL {
				return true
			}
		case host.String():
			if v.Type == dns.TypeA || v.Type == dns.TypeALL {
				return true
			}
		}
	}
	return false
}

// A one-shot browser uses an ephemeral port (RFC 6762 §6.7). Bonjour
// clients on port 5353 can also request unicast answers with the QU bit.
func (c Candidate) reply(q dns.Message, port uint16) ([]byte, bool, error) {
	legacy := port != 5353
	unicast := true
	meta := false
	for _, v := range q.Questions {
		if v.Class&0x8000 == 0 {
			unicast = false
		}
		if strings.EqualFold(v.Name.String(), metaService) && v.Class&0x7fff == dns.ClassINET &&
			(v.Type == dns.TypePTR || v.Type == dns.TypeALL) {
			meta = true
		}
	}
	var original *dns.Message
	if legacy {
		original = &q
	}
	packet, err := c.announce(30, original)
	if err != nil || !meta {
		return packet, legacy || unicast, err
	}
	var m dns.Message
	if err = m.Unpack(packet); err != nil {
		return nil, false, err
	}
	m.Answers = append(m.Answers, dns.Resource{
		Header: dns.ResourceHeader{Name: dns.MustNewName(metaService), Class: dns.ClassINET, TTL: m.Answers[0].Header.TTL},
		Body:   &dns.PTRResource{PTR: dns.MustNewName(Service)},
	})
	packet, err = m.Pack()
	return packet, legacy || unicast, err
}

func options(conn *net.UDPConn, lan LAN) error {
	p := ipv4.NewPacketConn(conn)
	if err := p.SetMulticastInterface(&lan.Interface); err != nil {
		return err
	}
	if err := p.SetTTL(255); err != nil {
		return err
	}
	if err := p.SetMulticastTTL(255); err != nil {
		return err
	}
	return p.SetMulticastLoopback(true)
}

// Advertise binds multicast only on the interface selected in the GUI. On
// withdrawal send a goodbye before closing the socket, including on timeout.
func Advertise(t Ticket, lan LAN) (func(), error) {
	if err := t.Validate(time.Now()); err != nil {
		return nil, err
	}
	if netip.MustParseAddrPort(t.Address).Addr() != lan.IP {
		return nil, errors.New("wrong setup interface")
	}
	return advertise(t.Candidate(), lan)
}

func advertise(c Candidate, lan LAN) (func(), error) {
	data, err := c.announce(30, nil)
	if err != nil {
		return nil, err
	}
	conn, err := net.ListenMulticastUDP("udp4", &lan.Interface, group)
	if err != nil {
		return nil, err
	}
	if err = options(conn, lan); err == nil {
		_, err = conn.WriteToUDP(data, group)
	}
	if err != nil {
		conn.Close()
		return nil, err
	}
	done := make(chan struct{})
	stop := make(chan struct{})
	go func() {
		defer close(done)
		defer conn.Close()
		defer func() { goodbye, _ := c.announce(0, nil); _, _ = conn.WriteToUDP(goodbye, group) }()
		next := time.Now().Add(time.Second)
		var last time.Time
		buf := make([]byte, 1500)
		for time.Now().Unix() < c.Expires {
			select {
			case <-stop:
				return
			default:
			}
			if time.Now().After(next) {
				_, _ = conn.WriteToUDP(data, group)
				next = time.Now().Add(15 * time.Second)
			}
			_ = conn.SetReadDeadline(minTime(next, time.Now().Add(250*time.Millisecond)))
			n, peer, err := conn.ReadFromUDPAddrPort(buf)
			if err != nil {
				if errors.Is(err, net.ErrClosed) {
					return
				}
				if e, ok := err.(net.Error); ok && e.Timeout() {
					continue
				}
				return
			}
			if !lan.Prefix.Contains(peer.Addr().Unmap()) || time.Since(last) < 100*time.Millisecond {
				continue
			}
			var q dns.Message
			if q.Unpack(buf[:n]) != nil || !c.answers(q) {
				continue
			}
			last = time.Now()
			reply, unicast, err := c.reply(q, peer.Port())
			if err != nil {
				continue
			}
			if unicast {
				_, _ = conn.WriteToUDPAddrPort(reply, peer)
			} else {
				_, _ = conn.WriteToUDP(reply, group)
			}
		}
	}()
	return sync.OnceFunc(func() { close(stop); <-done }), nil
}

// Only combine records from the same complete response. Never join answers
// across interfaces, or use a host/IP supplied in arbitrary TXT data.
func parseCandidate(packet []byte, peer netip.AddrPort, id uint16, now time.Time) (Candidate, bool) {
	var m dns.Message
	var empty Candidate
	if !peer.Addr().IsPrivate() || !peer.Addr().Is4() || peer.Port() != 5353 || m.Unpack(packet) != nil || m.ID != id || !m.Response || !m.Authoritative || m.OpCode != 0 || m.Truncated || m.RCode != dns.RCodeSuccess {
		return empty, false
	}
	records := append(m.Answers, m.Additionals...)
	var c Candidate
	for _, r := range records {
		if ptr, ok := r.Body.(*dns.PTRResource); ok && strings.EqualFold(r.Header.Name.String(), Service) && r.Header.TTL > 0 && r.Header.Class&0x7fff == dns.ClassINET {
			name := strings.ToLower(ptr.PTR.String())
			tag := strings.TrimSuffix(strings.TrimPrefix(name, "windowsagent-"), "."+Service)
			if name != "windowsagent-"+tag+"."+Service || len(tag) != 12 || strings.Trim(tag, "0123456789abcdef") != "" || c.ID != "" {
				return empty, false
			}
			c.ID = tag
		}
	}
	if c.ID == "" {
		return empty, false
	}
	inst, host := c.names()
	var valid, hasIP, hasTXT bool
	for _, r := range records {
		if r.Header.TTL == 0 || r.Header.Class&0x7fff != dns.ClassINET {
			continue
		}
		atInstance := strings.EqualFold(r.Header.Name.String(), inst.String())
		switch v := r.Body.(type) {
		case *dns.SRVResource:
			if !atInstance {
				continue
			}
			if c.Address != "" || v.Port < 1024 || !strings.EqualFold(v.Target.String(), host.String()) {
				return empty, false
			}
			c.Address = netip.AddrPortFrom(peer.Addr(), v.Port).String()
		case *dns.TXTResource:
			if !atInstance {
				continue
			}
			if hasTXT {
				return empty, false
			}
			hasTXT = true
			for _, s := range v.TXT {
				k, value, ok := strings.Cut(s, "=")
				if !ok {
					continue
				}
				switch strings.ToLower(k) {
				case "v":
					if valid || value != "1" {
						return empty, false
					}
					valid = true
				case "expires":
					expiry, err := strconv.ParseInt(value, 10, 64)
					if c.Expires != 0 || err != nil || expiry <= 0 {
						return empty, false
					}
					c.Expires = expiry
				}
			}
		case *dns.AResource:
			if !strings.EqualFold(r.Header.Name.String(), host.String()) {
				continue
			}
			if hasIP || netip.AddrFrom4(v.A) != peer.Addr() {
				return empty, false
			}
			hasIP = true
		}
	}
	if !valid || !hasIP || c.Address == "" || c.Expires <= now.Unix() || c.Expires > now.Add(Lifetime+time.Minute).Unix() {
		return empty, false
	}
	return c, true
}

// Discover sends a bounded DNS-SD legacy query per private interface. The
// ephemeral source port allows coexistence with the system Bonjour daemon.
func Discover(ctx context.Context) ([]Candidate, error) {
	lans, err := Interfaces()
	if err != nil {
		return nil, err
	}
	if len(lans) == 0 {
		return nil, errors.New("no private LAN IPv4 interface")
	}
	type result struct {
		entries []Candidate
		err     error
	}
	results := make(chan result, len(lans))
	for _, lan := range lans {
		go func() { entries, err := browse(ctx, lan); results <- result{entries, err} }()
	}
	unique := map[Candidate]bool{}
	var failures []error
	for range lans {
		r := <-results
		if r.err != nil {
			failures = append(failures, r.err)
		}
		for _, c := range r.entries {
			unique[c] = true
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if len(failures) == len(lans) {
		return nil, fmt.Errorf("Bonjour unavailable: %w", errors.Join(failures...))
	}
	list := make([]Candidate, 0, len(unique))
	for c := range unique {
		list = append(list, c)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Address == list[j].Address {
			return list[i].ID < list[j].ID
		}
		return list[i].Address < list[j].Address
	})
	return list, nil
}

func browse(ctx context.Context, lan LAN) ([]Candidate, error) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: lan.IP.AsSlice()})
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if err = options(conn, lan); err != nil {
		return nil, err
	}
	var nonce [2]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	q := dns.Message{Header: dns.Header{ID: binary.BigEndian.Uint16(nonce[:])}, Questions: []dns.Question{{Name: dns.MustNewName(Service), Type: dns.TypePTR, Class: dns.ClassINET}}}
	packet, err := q.Pack()
	if err != nil {
		return nil, err
	}
	var entries []Candidate
	buf := make([]byte, 1500)
	for attempt := 0; attempt < 2; attempt++ {
		if _, err = conn.WriteToUDP(packet, group); err != nil {
			return nil, err
		}
		_ = conn.SetReadDeadline(time.Now().Add(1300 * time.Millisecond))
		for len(entries) < 128 {
			n, source, err := conn.ReadFromUDPAddrPort(buf)
			if err != nil {
				if e, ok := err.(net.Error); ok && e.Timeout() {
					break
				}
				return nil, err
			}
			source = netip.AddrPortFrom(source.Addr().Unmap(), source.Port())
			if !lan.Prefix.Contains(source.Addr()) {
				continue
			}
			if c, ok := parseCandidate(buf[:n], source, q.ID, time.Now()); ok {
				entries = append(entries, c)
			}
		}
	}
	return entries, nil
}
