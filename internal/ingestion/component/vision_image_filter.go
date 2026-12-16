//
// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//

package component

import (
	"bytes"
	"image"
	"math"
	"math/bits"
	"strings"

	"ragflow/internal/common"
	"ragflow/internal/deepdoc/parser/pdf/util"
	deepdoctype "ragflow/internal/deepdoc/parser/type"
)

// defaultVisionMinImageSide is the shortest side, in pixels, an embedded image
// needs before it is sent to the vision model. PDF crops are rendered at the
// layout scale, so 64 px is roughly a 20 pt square on the page: icons, bullets
// and symbols, not figures.
const defaultVisionMinImageSide = 64

// visionRepeatMaxDistance is the largest Hamming distance, out of 256 bits,
// at which two images count as the same picture. It absorbs the small
// differences between crops of one logo on different pages.
const visionRepeatMaxDistance = 10

// visionRepeatMaxAspectDiff is the largest relative difference in aspect ratio
// two images may have and still count as the same picture.
const visionRepeatMaxAspectDiff = 0.10

// visionDHashFlatTolerance is the brightness step, about 0.5% of full scale,
// below which two neighbouring cells count as equal, so compression noise in
// flat areas does not flip hash bits.
const visionDHashFlatTolerance = 0xffff / 200

// visionImageFilter decides, in document order, which embedded images are
// worth a vision-model call. It skips images below a minimum size and every
// repeat of an image already sent, so a logo on each page costs one call.
// It is used from one goroutine only.
type visionImageFilter struct {
	skipRepeats bool
	minSide     int
	seen        []visionFingerprint

	sent    int
	repeats int
	small   int
}

type visionFingerprint struct {
	hash   [4]uint64
	aspect float64
}

// visionSkipReason says why an image was not sent to the vision model.
type visionSkipReason int

const (
	visionSend visionSkipReason = iota
	visionSkipRepeat
	visionSkipSmall
)

func newVisionImageFilter(vision visionSettings) *visionImageFilter {
	return &visionImageFilter{skipRepeats: vision.skipRepeatedImages, minSide: vision.minImageSide}
}

// visionMinImageSide reads VISION_MIN_IMAGE_PX; 0 turns the size check off.
func visionMinImageSide() int {
	n := common.GetEnvInt(common.EnvVisionMinImagePx, defaultVisionMinImageSide)
	if n < 0 {
		return defaultVisionMinImageSide
	}
	return n
}

func (f *visionImageFilter) enabled() bool {
	return f != nil && (f.skipRepeats || f.minSide > 0)
}

// check classifies one image. Images that cannot be decoded here (remote URLs,
// formats without a registered decoder) are always sent, as before.
func (f *visionImageFilter) check(resource *visionImage) visionSkipReason {
	if !f.enabled() || resource == nil {
		f.count(visionSend)
		return visionSend
	}
	img := resource.Core
	if img == nil {
		img = resource.Raster
	}
	if img == nil {
		img = decodeVisionImage(resource.VLMData)
	}
	if img == nil {
		f.count(visionSend)
		return visionSend
	}
	b := img.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		f.count(visionSend)
		return visionSend
	}
	if f.minSide > 0 && min(b.Dx(), b.Dy()) < f.minSide {
		f.count(visionSkipSmall)
		return visionSkipSmall
	}
	if f.skipRepeats {
		fp := visionFingerprint{hash: visionDHash(img), aspect: float64(b.Dx()) / float64(b.Dy())}
		for _, prev := range f.seen {
			if prev.matches(fp) {
				f.count(visionSkipRepeat)
				return visionSkipRepeat
			}
		}
		f.seen = append(f.seen, fp)
	}
	f.count(visionSend)
	return visionSend
}

func (f *visionImageFilter) count(reason visionSkipReason) {
	if f == nil {
		return
	}
	switch reason {
	case visionSkipRepeat:
		f.repeats++
	case visionSkipSmall:
		f.small++
	default:
		f.sent++
	}
}

func (a visionFingerprint) matches(b visionFingerprint) bool {
	larger := max(a.aspect, b.aspect)
	if larger <= 0 || (larger-min(a.aspect, b.aspect))/larger > visionRepeatMaxAspectDiff {
		return false
	}
	distance := 0
	for i := range a.hash {
		distance += bits.OnesCount64(a.hash[i] ^ b.hash[i])
	}
	return distance <= visionRepeatMaxDistance
}

// decodeVisionImage decodes an inline image payload (a data URI or bare
// base64). It returns nil for URLs and anything it cannot decode.
func decodeVisionImage(payload string) image.Image {
	payload = strings.TrimSpace(payload)
	if payload == "" || strings.HasPrefix(payload, "http://") || strings.HasPrefix(payload, "https://") {
		return nil
	}
	raw, err := decodeVisionPayload(payload)
	if err != nil {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	return img
}

// visionDHash is a 256-bit difference hash: the image is reduced to a 17x16
// grayscale grid, composited on white so transparent logos hash like their
// printed form, and each bit records whether a cell is darker than its right
// neighbour. It ignores scale, so one logo cropped at slightly different sizes
// hashes the same.
func visionDHash(img image.Image) [4]uint64 {
	const cols, rows = 17, 16
	b := img.Bounds()
	var grid [rows][cols]float64
	for y := 0; y < rows; y++ {
		y0 := b.Min.Y + y*b.Dy()/rows
		y1 := max(b.Min.Y+(y+1)*b.Dy()/rows, y0+1)
		stepY := max(1, (y1-y0)/8)
		for x := 0; x < cols; x++ {
			x0 := b.Min.X + x*b.Dx()/cols
			x1 := max(b.Min.X+(x+1)*b.Dx()/cols, x0+1)
			stepX := max(1, (x1-x0)/8)
			var sum float64
			var n int
			for yy := y0; yy < y1 && yy < b.Max.Y; yy += stepY {
				for xx := x0; xx < x1 && xx < b.Max.X; xx += stepX {
					r, g, bl, a := img.At(xx, yy).RGBA()
					lum := (299*float64(r) + 587*float64(g) + 114*float64(bl)) / 1000
					sum += lum + float64(0xffff-a)
					n++
				}
			}
			if n > 0 {
				grid[y][x] = sum / float64(n)
			}
		}
	}
	var hash [4]uint64
	bit := 0
	for y := 0; y < rows; y++ {
		for x := 0; x < cols-1; x++ {
			if grid[y][x+1]-grid[y][x] > visionDHashFlatTolerance {
				hash[bit/64] |= 1 << (bit % 64)
			}
			bit++
		}
	}
	return hash
}

// visionCoreCrop cuts the bare region the positions cover from the rendered
// pages, scaled by zoom, without the context bands and overlay added to the
// image the model sees. It handles positions on a single page; for anything
// else it returns nil and the filter falls back to the full crop.
func visionCoreCrop(positions []deepdoctype.Position, pages map[int]image.Image, zoom float64) image.Image {
	if len(positions) == 0 || zoom <= 0 {
		return nil
	}
	page := -1
	var left, top, right, bottom float64
	for i, pos := range positions {
		if len(pos.PageNumbers) != 1 {
			return nil
		}
		if i == 0 {
			page = pos.PageNumbers[0]
			left, top, right, bottom = pos.Left, pos.Top, pos.Right, pos.Bottom
			continue
		}
		if pos.PageNumbers[0] != page {
			return nil
		}
		left, top = math.Min(left, pos.Left), math.Min(top, pos.Top)
		right, bottom = math.Max(right, pos.Right), math.Max(bottom, pos.Bottom)
	}
	img := pages[page]
	if img == nil || right <= left || bottom <= top {
		return nil
	}
	core := util.FastCrop(img, int(left*zoom), int(top*zoom), int(math.Ceil(right*zoom)), int(math.Ceil(bottom*zoom)))
	if b := core.Bounds(); b.Dx() < 2 || b.Dy() < 2 {
		return nil
	}
	return core
}
