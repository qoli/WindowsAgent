package bootstrap

import (
	"bytes"
	"net"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	dns "golang.org/x/net/dns/dnsmessage"
)

func ptrQuery(name string, id uint16) dns.Message {
	return dns.Message{
		Header:    dns.Header{ID: id},
		Questions: []dns.Question{{Name: dns.MustNewName(name), Type: dns.TypePTR, Class: dns.ClassINET}},
	}
}

func TestBonjourPacket(t *testing.T) {
	now := time.Now()
	ticket := Ticket{Address: "192.168.10.9:52001", Pin: "123456abcdef" + strings.Repeat("1", 52), Expires: now.Add(Lifetime).Unix()}
	c := ticket.Candidate()
	peer := netip.MustParseAddrPort("192.168.10.9:5353")
	q := ptrQuery(Service, 73)
	if !c.answers(q) || c.answers(ptrQuery("_http._tcp.local.", 0)) {
		t.Fatal("service match")
	}
	packet, uni, err := c.reply(q, 40001)
	if err != nil || !uni || bytes.Contains(packet, []byte(ticket.Pin)) {
		t.Fatal("legacy response", err)
	}
	var response dns.Message
	if err = response.Unpack(packet); err != nil || response.ID != q.ID || len(response.Questions) != 1 || response.Questions[0] != q.Questions[0] || len(response.Answers) != 4 {
		t.Fatal("legacy envelope", err)
	}
	for _, r := range response.Answers {
		if r.Header.Class != dns.ClassINET || r.Header.TTL > 10 {
			t.Fatal("legacy TTL or flush")
		}
	}
	if got, ok := parseCandidate(packet, peer, q.ID, now); !ok || got != c {
		t.Fatalf("browse: %+v %v", got, ok)
	}
	if _, ok := parseCandidate(packet, peer, q.ID+1, now); ok {
		t.Fatal("wrong query ID")
	}
	if _, ok := parseCandidate(packet, peer, q.ID, now.Add(Lifetime)); ok {
		t.Fatal("stale")
	}
	for _, address := range []string{"192.168.10.9:2345", "192.168.10.8:5353", "203.0.113.1:5353", "[fd00::1]:5353"} {
		if _, ok := parseCandidate(packet, netip.MustParseAddrPort(address), q.ID, now); ok {
			t.Fatal(address)
		}
	}
	for _, mutate := range []func(*dns.Message){
		func(m *dns.Message) { m.Answers = m.Answers[:3] },
		func(m *dns.Message) { m.Truncated = true },
		func(m *dns.Message) { m.Answers[0].Header.TTL = 0 },
		func(m *dns.Message) { m.Answers = append(m.Answers, m.Answers[1]) },
		func(m *dns.Message) { m.Answers[1].Body.(*dns.SRVResource).Target = dns.MustNewName("other.local.") },
		func(m *dns.Message) { m.Answers[2].Body.(*dns.TXTResource).TXT = []string{"v=2"} },
		func(m *dns.Message) {
			m.Answers[2].Body.(*dns.TXTResource).TXT = append(m.Answers[2].Body.(*dns.TXTResource).TXT, "expires=1")
		},
	} {
		var m dns.Message
		if err = m.Unpack(packet); err != nil {
			t.Fatal(err)
		}
		mutate(&m)
		corrupt, err := m.Pack()
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := parseCandidate(corrupt, peer, q.ID, now); ok {
			t.Fatal("corrupt candidate")
		}
	}
	inst, host := c.names()
	for _, query := range []dns.Question{{Name: inst, Type: dns.TypeSRV, Class: dns.ClassINET}, {Name: inst, Type: dns.TypeTXT, Class: dns.ClassINET}, {Name: host, Type: dns.TypeA, Class: dns.ClassINET}} {
		if !c.answers(dns.Message{Questions: []dns.Question{query}}) {
			t.Fatal(query)
		}
	}
	multi, uni, err := c.reply(q, 5353)
	if err != nil || uni {
		t.Fatal("multicast reply")
	}
	if err = response.Unpack(multi); err != nil || response.ID != 0 || len(response.Questions) != 0 || response.Answers[1].Header.Class&0x8000 == 0 {
		t.Fatal("multicast envelope", err)
	}
	q.Questions[0].Class |= 0x8000
	if _, uni, err = c.reply(q, 5353); err != nil || !uni || !c.answers(q) {
		t.Fatal("QU reply", err)
	}
	meta := ptrQuery(metaService, 0)
	multi, _, err = c.reply(meta, 5353)
	if err != nil || !c.answers(meta) || response.Unpack(multi) != nil || len(response.Answers) != 5 || response.Answers[4].Body.(*dns.PTRResource).PTR.String() != Service {
		t.Fatal("service enumeration", err)
	}
	goodbye, err := c.announce(0, nil)
	if err != nil || response.Unpack(goodbye) != nil {
		t.Fatal(err)
	}
	for _, r := range response.Answers {
		if r.Header.TTL != 0 {
			t.Fatal("missing goodbye")
		}
	}
	if _, ok := parseCandidate(goodbye, peer, 0, now); ok {
		t.Fatal("goodbye accepted")
	}
}

func TestBonjourLoopback(t *testing.T) {
	if os.Getenv("WINDOWSAGENT_TEST_MDNS_LOOPBACK") != "1" {
		t.Skip("requires system multicast on the loopback interface")
	}
	interfaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	lan := LAN{IP: netip.MustParseAddr("127.0.0.1"), Prefix: netip.MustParsePrefix("127.0.0.0/8")}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagLoopback != 0 {
			lan.Interface = iface
			break
		}
	}
	if lan.Interface.Index == 0 {
		t.Fatal("no loopback")
	}
	c := Candidate{ID: "012345abcdef", Address: "127.0.0.1:48991", Expires: time.Now().Add(time.Minute).Unix()}
	withdraw, err := advertise(c, lan)
	if err != nil {
		t.Fatal(err)
	}
	defer withdraw()
	client, err := net.ListenUDP("udp4", &net.UDPAddr{IP: lan.IP.AsSlice()})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err = options(client, lan); err != nil {
		t.Fatal(err)
	}
	question := ptrQuery(Service, 3456)
	packet, _ := question.Pack()
	query := func() bool {
		if _, err := client.WriteToUDP(packet, group); err != nil {
			t.Fatal(err)
		}
		if err := client.SetReadDeadline(time.Now().Add(1200 * time.Millisecond)); err != nil {
			t.Fatal(err)
		}
		for {
			buf := make([]byte, 1500)
			n, addr, err := client.ReadFromUDP(buf)
			if err != nil {
				if e, ok := err.(net.Error); ok && e.Timeout() {
					return false
				}
				t.Fatal(err)
			}
			var m dns.Message
			if addr.IP.IsLoopback() && addr.Port == 5353 && m.Unpack(buf[:n]) == nil && m.Response && m.ID == question.ID && bytes.Contains(buf[:n], []byte(c.ID)) {
				return true
			}
		}
	}
	if !query() {
		t.Fatal("no mDNS answer")
	}
	withdraw()
	if query() {
		t.Fatal("advertising after withdrawal")
	}
}
