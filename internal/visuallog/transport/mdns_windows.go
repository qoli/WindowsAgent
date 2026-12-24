//go:build windows && amd64

// Package transport owns the Visual Log model connection on Windows.
package transport

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// A Bonjour host in the form label.local is link-local (RFC 6762 §3).
// Windows GetAddrInfo may return cached negative unicast answers while
// DNSAPI still has the correct multicast record. Keep the HTTP authority
// intact, including TLS verification. Never persist an address across dials.
func ModelDialer(host string, dialer *net.Dialer) (func(context.Context, string, string) (net.Conn, error), string) {
	name := strings.TrimSuffix(strings.ToLower(host), ".")
	label, suffix := strings.CutSuffix(name, ".local")
	if !suffix || label == "" || strings.Contains(label, ".") {
		return dialer.DialContext, "system"
	}
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		destination, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		if !strings.EqualFold(destination, host) {
			// An explicitly configured HTTP proxy has its own authority.
			return dialer.DialContext(ctx, network, address)
		}
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		ip, err := resolveLocal(ctx, name)
		if err != nil {
			return nil, fmt.Errorf("resolve model Bonjour name: %w", err)
		}
		return dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
	}, "windows-mdns-ipv4"
}

// The following layouts mirror MDNS_QUERY_REQUEST, MDNS_QUERY_HANDLE
// and DNS_QUERY_RESULT in the Windows SDK (windns.h, amd64).
type mdnsRequest struct {
	version, refs    uint32
	name             *uint16
	kind             uint16
	options          uint64
	index            uint32
	callback, cookie uintptr
	received, resend uint32
}
type mdnsHandle struct {
	name                     [256]uint16
	kind                     uint16
	subscription, parameters uintptr
	state                    [2]uint32
}
type mdnsResult struct {
	version, status uint32
	options         uint64
	records         *windows.DNSRecord
	reserved        uintptr
}
type mdnsLookup struct {
	host   string
	result chan mdnsAnswer
}
type mdnsAnswer struct {
	addr netip.Addr
	err  error
}

var (
	dnsAPI       = windows.NewLazySystemDLL("dnsapi.dll")
	startMDNS    = dnsAPI.NewProc("DnsStartMulticastQuery")
	stopMDNS     = dnsAPI.NewProc("DnsStopMulticastQuery")
	mdnsCallback = sync.OnceValue(func() uintptr { return windows.NewCallback(onMDNS) })
	nextLookup   atomic.Uint64
	lookups      sync.Map
)

func resolveLocal(ctx context.Context, host string) (netip.Addr, error) {
	if err := ctx.Err(); err != nil {
		return netip.Addr{}, err
	}
	if err := startMDNS.Find(); err != nil {
		return netip.Addr{}, err
	}
	if err := stopMDNS.Find(); err != nil {
		return netip.Addr{}, err
	}
	// DnsStartMulticastQuery uses an unrooted name. On Windows a trailing
	// dot can register successfully without ever delivering an answer.
	name, err := windows.UTF16PtrFromString(host)
	if err != nil {
		return netip.Addr{}, err
	}
	id := uintptr(nextLookup.Add(1))
	q := mdnsLookup{host: host, result: make(chan mdnsAnswer, 1)}
	lookups.Store(id, q)
	defer lookups.Delete(id)
	req := &mdnsRequest{version: 1, name: name, kind: windows.DNS_TYPE_A, callback: mdnsCallback(), cookie: id}
	handle := new(mdnsHandle)
	var pins runtime.Pinner
	pins.Pin(req)
	pins.Pin(name)
	pins.Pin(handle)
	defer pins.Unpin()
	status, _, _ := startMDNS.Call(uintptr(unsafe.Pointer(req)), uintptr(unsafe.Pointer(handle)))
	if status != 0 {
		return netip.Addr{}, fmt.Errorf("start mDNS query: %w", windows.Errno(status))
	}
	var answer mdnsAnswer
	select {
	case answer = <-q.result:
	case <-ctx.Done():
		answer.err = ctx.Err()
	}
	// A late cancellation callback must never complete the next dial.
	lookups.Delete(id)
	status, _, _ = stopMDNS.Call(uintptr(unsafe.Pointer(handle)))
	if status != 0 {
		return netip.Addr{}, fmt.Errorf("stop mDNS query: %w", windows.Errno(status))
	}
	return answer.addr, answer.err
}

func onMDNS(cookie uintptr, _ *mdnsHandle, r *mdnsResult) uintptr {
	if r == nil {
		return 0
	}
	if r.records != nil {
		defer windows.DnsRecordListFree(r.records, 1)
	}
	value, ok := lookups.Load(cookie)
	if !ok {
		return 0
	}
	q := value.(mdnsLookup)
	var answer mdnsAnswer
	if r.status != 0 {
		answer.err = windows.Errno(r.status)
	} else {
		answer.addr, answer.err = localAddress(q.host, r.records)
		if !answer.addr.IsValid() && answer.err == nil {
			return 0
		}
	}
	select {
	case q.result <- answer:
	default:
	}
	return 0
}

// Require one live, exact private IPv4 address. Ignore unrelated additional
// records, withdrawals and IPv6 records without a usable interface scope.
func localAddress(host string, records *windows.DNSRecord) (netip.Addr, error) {
	var addr netip.Addr
	for r := records; r != nil; r = r.Next {
		if r.Type != windows.DNS_TYPE_A || r.Length != 4 || r.Ttl == 0 || r.Name == nil ||
			!strings.EqualFold(strings.TrimSuffix(windows.UTF16PtrToString(r.Name), "."), host) {
			continue
		}
		ip := netip.AddrFrom4([4]byte(r.Data[:4]))
		if !ip.IsPrivate() && !ip.IsLinkLocalUnicast() {
			return netip.Addr{}, errors.New("non-LAN model address")
		}
		if addr.IsValid() && addr != ip {
			return netip.Addr{}, errors.New("ambiguous model Bonjour address")
		}
		addr = ip
	}
	return addr, nil
}
