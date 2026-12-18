// Package feed defines the only data shared by the V9 reader and map viewer.
// Never add log lines, screenshots, seed values or process metadata here.
package feed

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/netip"
)

const (
	Version  = "poe2-map-v9/1"
	MaxBody  = 2 << 20
	TileSize = 256
)

type Point [2]int

type Tile struct {
	Origin Point  `json:"origin"`
	Mask   []byte `json:"mask"` // Indexed PNG: transparent, wall or frontier only.
}

type Frame struct {
	Bounds      []Point   `json:"bounds,omitempty"`
	Version     string    `json:"version"`
	At          int64     `json:"at"` // UTC Unix milliseconds
	Status      string    `json:"status"`
	Area        string    `json:"area,omitempty"`
	From        string    `json:"from,omitempty"`
	Level       int       `json:"level,omitempty"`
	Segment     int64     `json:"segment,omitempty"`
	Mode        string    `json:"mode,omitempty"`
	Player      *Point    `json:"player,omitempty"`
	Aim         *Point    `json:"aim,omitempty"`
	Shape       string    `json:"shape,omitempty"`
	Trail       [][]Point `json:"trail,omitempty"`
	Tiles       []Tile    `json:"tiles,omitempty"`
	Doors       []Point   `json:"doors,omitempty"`
	Transitions []Point   `json:"transitions,omitempty"`
	Beacons     []Point   `json:"beacons,omitempty"`
	Waypoints   []Point   `json:"waypoints,omitempty"` // Repeated ring-and-triangle glyphs in map coordinates.
}

func Signature(key, body []byte) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(Version + "\n"))
	m.Write(body)
	return hex.EncodeToString(m.Sum(nil))
}

func Private(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsLoopback() || ip.IsPrivate() || netip.MustParsePrefix("100.64.0.0/10").Contains(ip)
}
