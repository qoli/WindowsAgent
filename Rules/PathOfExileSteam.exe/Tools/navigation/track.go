// Research-only POE2 minimap navigator. All geometry in Evidence 1080p pixels.
package main

import (
	"math"
	"math/cmplx"
)

const (
	width  = 360
	height = 270
	cx     = width / 2
	cy     = height / 2
	n      = 256
)

type Pt struct{ X, Y float64 }

func (p Pt) Add(q Pt) Pt        { return Pt{p.X + q.X, p.Y + q.Y} }
func (p Pt) Sub(q Pt) Pt        { return Pt{p.X - q.X, p.Y - q.Y} }
func (p Pt) Scale(s float64) Pt { return Pt{p.X * s, p.Y * s} }
func (p Pt) Norm() float64      { return math.Hypot(p.X, p.Y) }
func (p Pt) Dot(q Pt) float64   { return p.X*q.X + p.Y*q.Y }
func (p Pt) Unit() Pt {
	if d := p.Norm(); d > 1e-6 {
		return p.Scale(1 / d)
	}
	return Pt{}
}
func (p Pt) angle() float64 { return math.Atan2(p.Y, p.X) * 180 / math.Pi }
func round(a float64) int   { return int(math.Round(a)) }
func abs(a int) int {
	if a < 0 {
		return -a
	}
	return a
}

type rgb struct{ r, g, b byte }
type crop [width * height]rgb
type Image struct {
	pixels   *crop
	luma     [width * height]int
	spectrum []complex128
	Mark     int
	Label    int
	AreaText bool
}

func inspect(p *crop) *Image {
	f := &Image{pixels: p}
	var rows [106]int
	for k, c := range p {
		r, g, b := int(c.r), int(c.g), int(c.b)
		x, y := k%width, k/width
		f.luma[k] = (r + 2*g + b) / 4
		if abs(x-cx) <= 5 && abs(y-cy) <= 4 && r > 180 && g > 80 && r-g > 20 && r-b > 70 {
			f.Mark++
		}
		if x > 225 && x < 353 && y > 5 && y < 106 && r > 115 && r > g+24 && g > b+28 && g > 65 {
			f.Label++
			rows[y]++
		}
	}
	f.AreaText = f.Label > 950 && areaText(rows)
	return f
}
func (f *Image) visible() bool { return f.Mark >= 8 && f.Mark <= 44 }

var roots [n]complex128

func init() {
	for k := range roots {
		roots[k] = cmplx.Rect(1, -2*math.Pi*float64(k)/n)
	}
}
func fft(a []complex128) {
	for i, j := 1, 0; i < n; i++ {
		bit := n / 2
		for j&bit != 0 {
			j ^= bit
			bit >>= 1
		}
		j ^= bit
		if i < j {
			a[i], a[j] = a[j], a[i]
		}
	}
	for size := 2; size <= n; size *= 2 {
		half := size / 2
		for start := 0; start < n; start += size {
			for j := 0; j < half; j++ {
				i := start + j
				v := a[i+half] * roots[j*(n/size)]
				a[i], a[i+half] = a[i]+v, a[i]-v
			}
		}
	}
}
func fft2(a []complex128) {
	for q := 0; q < 2; q++ {
		for i := 0; i < n; i++ {
			fft(a[i*n : (i+1)*n])
		}
		for i := 0; i < n; i++ {
			for j := i + 1; j < n; j++ {
				a[i*n+j], a[j*n+i] = a[j*n+i], a[i*n+j]
			}
		}
	}
}
func (f *Image) contrastAt(i int) int {
	g := f.luma[:]
	return max(0, min(95, g[i]-(g[i-3]+g[i+3]+g[i-3*width]+g[i+3*width])/4-4))
}

func (f *Image) spectrumOf() []complex128 {
	if f.spectrum != nil {
		return f.spectrum
	}
	a := make([]complex128, n*n)
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			if abs(x-n/2) < 10 && abs(y-n/2) < 10 {
				continue
			}
			i := (y+cy-n/2)*width + x + cx - n/2
			v := f.contrastAt(i)
			w := float64(min(32, x, y, n-1-y, n-1-x)) / 32
			a[y*n+x] = complex(w*float64(v), 0)
		}
	}
	fft2(a)
	f.spectrum = a
	return a
}

type registration struct {
	Delta       Pt
	Peak, Ratio float64
}

func (r registration) good() bool { return r.Peak > .072 && r.Ratio > 1.55 && r.Delta.Norm() < 113 }
func displacement(old, now *Image) registration {
	return correlate(old.spectrumOf(), now.spectrumOf())
}

func correlate(a, b []complex128) registration {
	corr := make([]complex128, n*n)
	for k := range corr {
		z := cmplx.Conj(a[k]) * b[k]
		d := math.Sqrt(real(z)*real(z) + imag(z)*imag(z))
		corr[k] = z / complex(d+100, 0)
	}
	fft2(corr)
	best, peak, second := 0, 0., 0.
	for k, z := range corr {
		if v := real(z); v > peak {
			peak = v
			best = k
		}
	}
	x, y := best%n, best/n
	for k, z := range corr {
		if v := real(z); v > second && (abs((k%n-x+n+n/2)%n-n/2) > 3 || abs((k/n-y+n+n/2)%n-n/2) > 3) {
			second = v
		}
	}
	val := func(i, j int) float64 { return real(corr[((y+j+n)%n)*n+(x+i+n)%n]) }
	interp := func(a, b float64) float64 { return .5 * (b - a) / max(1e-6, 2*peak-a-b) }
	dx := float64((x+n/2)%n-n/2) + interp(val(-1, 0), val(1, 0))
	dy := float64((y+n/2)%n-n/2) + interp(val(0, -1), val(0, 1))
	return registration{Pt{dx, dy}, peak / (n * n), peak / max(1, second)}
}
