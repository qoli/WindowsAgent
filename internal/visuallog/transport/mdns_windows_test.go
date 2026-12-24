//go:build windows && amd64

package transport

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestMDNSWindowsLayouts(t *testing.T) {
	if unsafe.Sizeof(mdnsHandle{}) != 544 || unsafe.Sizeof(mdnsRequest{}) != 64 || unsafe.Offsetof(mdnsRequest{}.callback) != 40 || unsafe.Sizeof(mdnsResult{}) != 32 {
		t.Fatal("unexpected windns.h layout")
	}
}

func TestModelDialerOnlyUsesMDNSForSingleLocalLabel(t *testing.T) {
	for host, want := range map[string]string{"machine.local": "windows-mdns-ipv4", "Example.LOCAL.": "windows-mdns-ipv4", "machine.local.example": "system", "127.0.0.1": "system", "::1": "system", "other": "system", "service.example.local": "system"} {
		dial, mode := ModelDialer(host, &net.Dialer{})
		if mode != want {
			t.Fatal(host, mode)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := dial(ctx, "tcp", net.JoinHostPort(host, "8001")); !errors.Is(err, context.Canceled) {
			t.Fatal(host, err)
		}
	}
}

func TestExactLiveBonjourAddress(t *testing.T) {
	name, err := windows.UTF16PtrFromString("Fixture.local.")
	if err != nil {
		t.Fatal(err)
	}
	first := windows.DNSRecord{Name: name, Type: windows.DNS_TYPE_A, Length: 4, Ttl: 30, Data: [40]byte{192, 168, 1, 2}}
	duplicate := first
	first.Next = &duplicate
	addr, err := localAddress("fixture.local", &first)
	if err != nil || addr != netip.MustParseAddr("192.168.1.2") {
		t.Fatal(addr, err)
	}
	duplicate.Data[3]++
	if _, err := localAddress("fixture.local", &first); err == nil {
		t.Fatal("ambiguous")
	}
	duplicate.Ttl = 0
	if addr, err := localAddress("other.local", &first); err != nil || addr.IsValid() {
		t.Fatal("unrelated owner")
	}
	first.Data[0] = 8
	if _, err := localAddress("fixture.local", &first); err == nil {
		t.Fatal("public model address")
	}
	first.Ttl = 0
	if addr, err := localAddress("fixture.local", &first); err != nil || addr.IsValid() {
		t.Fatal("withdrawn")
	}
}
