package main

import "errors"

const (
	evidenceW = 1920
	evidenceH = 1080
	mapX      = 1550
	mapY      = 6
)

// minimapCrop is the sole pixel input to the navigator. WindowsAgent
// supplies bottom-up BGRX, the replay supplies top-down RGB.
func minimapCrop(pixels []byte) (*crop, error) {
	if len(pixels) != evidenceW*evidenceH*4 {
		return nil, errors.New("invalid Evidence BGRX frame length")
	}
	dst := new(crop)
	for y := 0; y < height; y++ {
		offset := ((evidenceH-1-mapY-y)*evidenceW + mapX) * 4
		row := pixels[offset : offset+width*4]
		for x := 0; x < width; x++ {
			dst[y*width+x] = rgb{row[4*x+2], row[4*x+1], row[4*x]}
		}
	}
	return dst, nil
}
