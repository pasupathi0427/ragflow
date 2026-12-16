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
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"math"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/deepdoc/parser/pdf/util"
	deepdoctype "ragflow/internal/deepdoc/parser/type"
	"ragflow/internal/ingestion/component/progress"
	"ragflow/internal/parser/parser"
	"ragflow/internal/utility"
)

// Two distinct "logos": vertical bars, and a ring. Both are drawn from
// normalized coordinates, so any size renders the same picture.
func barsLogo(x, y float64) bool { return int(x*8)%2 == 0 && y > 0.2 && y < 0.8 }

func ringLogo(x, y float64) bool {
	d := math.Hypot(x-0.5, y-0.5)
	return d > 0.25 && d < 0.4
}

func drawTestLogo(t *testing.T, w, h int, shape func(x, y float64) bool) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.RGBA{255, 255, 255, 255}
			if shape(float64(x)/float64(w), float64(y)/float64(h)) {
				c = color.RGBA{20, 60, 160, 255}
			}
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode logo: %v", err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func runFilteredEnhancement(t *testing.T, fileType utility.FileType, settings visionSettings, items []map[string]any) ([]map[string]any, int) {
	t.Helper()
	invoker := &visionEnhanceCaptureInvoker{}
	swapVisionGlobals(t, fakeResolver, invoker.invoke, fakePrompt)
	res, _, err := maybeDispatchVisionEnhancement(
		t.Context(), dao.DB, fileType, parser.ParseResult{JSON: parser.MapsToItems(items)},
		map[string]any{"tenant_id": "t1"}, settings, progress.Window{})
	if err != nil {
		t.Fatalf("maybeDispatchVisionEnhancement: %v", err)
	}
	return parser.ItemsToMaps(res.JSON), len(invoker.images)
}

var filterOn = visionSettings{skipRepeatedImages: true, minImageSide: defaultVisionMinImageSide}

func TestVisionImageFilter_RepeatedLogoDescribedOnce(t *testing.T) {
	logo := drawTestLogo(t, 240, 90, barsLogo)
	// The same logo cropped a little larger on some pages still counts.
	logoScaled := drawTestLogo(t, 252, 95, barsLogo)
	other := drawTestLogo(t, 240, 90, ringLogo)

	var items []map[string]any
	for page := 0; page < 10; page++ {
		payload := logo
		if page%3 == 2 {
			payload = logoScaled
		}
		items = append(items, map[string]any{"text": "", "image": payload, "doc_type_kwd": "image"})
	}
	items = append(items, map[string]any{"text": "", "image": other, "doc_type_kwd": "image"})

	got, calls := runFilteredEnhancement(t, utility.FileTypePDF, filterOn, items)
	if calls != 2 {
		t.Fatalf("VLM calls = %d, want 2 (one per distinct logo)", calls)
	}
	if got[0]["text"] == "" {
		t.Error("first logo has no description")
	}
	for i := 1; i < 10; i++ {
		if got[i]["text"] != "" {
			t.Errorf("repeat %d text = %q, want no description", i, got[i]["text"])
		}
	}
	if got[10]["text"] == "" {
		t.Error("distinct image has no description")
	}
}

func TestVisionImageFilter_SkipsSmallImages(t *testing.T) {
	items := []map[string]any{
		{"text": "icon", "image": drawTestLogo(t, 30, 30, ringLogo), "doc_type_kwd": "image"},
		{"text": "figure", "image": drawTestLogo(t, 400, 300, barsLogo), "doc_type_kwd": "image"},
	}
	got, calls := runFilteredEnhancement(t, utility.FileTypePDF, filterOn, items)
	if calls != 1 {
		t.Fatalf("VLM calls = %d, want 1 (the icon is skipped)", calls)
	}
	if got[0]["text"] != "icon" {
		t.Errorf("icon text = %q, want unchanged", got[0]["text"])
	}
	if got[1]["text"] == "figure" {
		t.Error("figure was not described")
	}
}

func TestVisionImageFilter_TablesAlwaysDescribed(t *testing.T) {
	table := drawTestLogo(t, 300, 200, barsLogo)
	items := []map[string]any{
		{"text": "<table>a</table>", "image": table, "doc_type_kwd": "table"},
		{"text": "<table>b</table>", "image": table, "doc_type_kwd": "table"},
		{"text": "<table>c</table>", "image": drawTestLogo(t, 20, 20, barsLogo), "doc_type_kwd": "table"},
	}
	_, calls := runFilteredEnhancement(t, utility.FileTypePDF, filterOn, items)
	if calls != 3 {
		t.Fatalf("VLM calls = %d, want 3 (tables are never filtered)", calls)
	}
}

func TestVisionImageFilter_StandaloneImageFileAlwaysDescribed(t *testing.T) {
	items := []map[string]any{{"text": "", "image": drawTestLogo(t, 30, 30, ringLogo), "doc_type_kwd": "image"}}
	_, calls := runFilteredEnhancement(t, utility.FileTypeVISUAL, filterOn, items)
	if calls != 1 {
		t.Fatalf("VLM calls = %d, want 1 for an image file", calls)
	}
}

func TestVisionImageFilter_DisabledSendsEveryImage(t *testing.T) {
	logo := drawTestLogo(t, 240, 90, barsLogo)
	items := []map[string]any{
		{"text": "", "image": logo, "doc_type_kwd": "image"},
		{"text": "", "image": logo, "doc_type_kwd": "image"},
		{"text": "", "image": drawTestLogo(t, 30, 30, ringLogo), "doc_type_kwd": "image"},
	}
	_, calls := runFilteredEnhancement(t, utility.FileTypePDF, visionSettings{}, items)
	if calls != 3 {
		t.Fatalf("VLM calls = %d, want 3 with the filter off", calls)
	}
}

func TestVisionImageFilter_UndecodablePayloadIsSent(t *testing.T) {
	f := newVisionImageFilter(filterOn)
	for i := 0; i < 2; i++ {
		if got := f.check(&visionImage{VLMData: "https://example.com/logo.png"}); got != visionSend {
			t.Fatalf("URL payload %d = %v, want send", i, got)
		}
	}
}

func TestVisionDHash_SeparatesDifferentPictures(t *testing.T) {
	a := decodeVisionImage(drawTestLogo(t, 240, 90, barsLogo))
	b := decodeVisionImage(drawTestLogo(t, 240, 90, ringLogo))
	if a == nil || b == nil {
		t.Fatal("test logos did not decode")
	}
	fa := visionFingerprint{hash: visionDHash(a), aspect: 240.0 / 90}
	fb := visionFingerprint{hash: visionDHash(b), aspect: 240.0 / 90}
	if fa.matches(fb) {
		t.Error("different logos matched as repeats")
	}
	// Same picture, very different shape: not a repeat.
	c := decodeVisionImage(drawTestLogo(t, 120, 120, barsLogo))
	if fa.matches(visionFingerprint{hash: visionDHash(c), aspect: 1}) {
		t.Error("logos with different aspect ratios matched as repeats")
	}
}

func TestNewParserComponent_ReadsVisionFilterSettings(t *testing.T) {
	build := func() visionSettings {
		t.Helper()
		c, err := NewParserComponent(map[string]any{"enable_vision_enhancement": true})
		if err != nil {
			t.Fatalf("NewParserComponent: %v", err)
		}
		return c.(*ParserComponent).vision
	}
	t.Setenv(common.EnvVisionMinImagePx, "")
	t.Setenv(common.EnvVisionSkipRepeatedImages, "")
	if got := build(); !got.skipRepeatedImages || got.minImageSide != defaultVisionMinImageSide {
		t.Errorf("defaults = repeats %v, min %d; want true, %d", got.skipRepeatedImages, got.minImageSide, defaultVisionMinImageSide)
	}
	t.Setenv(common.EnvVisionMinImagePx, "0")
	t.Setenv(common.EnvVisionSkipRepeatedImages, "false")
	if got := build(); got.skipRepeatedImages || got.minImageSide != 0 {
		t.Errorf("overrides = repeats %v, min %d; want false, 0", got.skipRepeatedImages, got.minImageSide)
	}
	t.Setenv(common.EnvVisionMinImagePx, "-5")
	if got := build(); got.minImageSide != defaultVisionMinImageSide {
		t.Errorf("negative min = %d, want default %d", got.minImageSide, defaultVisionMinImageSide)
	}
}

// drawTestPage renders a page at DlaScale with shape drawn in the box
// (in PDF points) and page-specific "text" bars above and below it.
func drawTestPage(box deepdoctype.Position, page int, shape func(x, y float64) bool) image.Image {
	zoom := deepdoctype.DlaScale
	img := image.NewRGBA(image.Rect(0, 0, int(600*zoom), int(800*zoom)))
	x0, y0 := int(box.Left*zoom), int(box.Top*zoom)
	x1, y1 := int(box.Right*zoom), int(box.Bottom*zoom)
	for y := 0; y < img.Bounds().Dy(); y++ {
		for x := 0; x < img.Bounds().Dx(); x++ {
			c := color.RGBA{255, 255, 255, 255}
			switch {
			case x >= x0 && x < x1 && y >= y0 && y < y1:
				if shape(float64(x-x0)/float64(x1-x0), float64(y-y0)/float64(y1-y0)) {
					c = color.RGBA{20, 60, 160, 255}
				}
			case (y/12)%2 == 0 && ((x/(9+page*7))+(y/24)*page)%3 == 0:
				c = color.RGBA{40, 40, 40, 255}
			}
			img.Set(x, y, c)
		}
	}
	return img
}

func TestVisionImageFilter_PDFLogoMatchesOnCoreRegion(t *testing.T) {
	box := deepdoctype.Position{PageNumbers: []int{0}, Left: 70, Right: 171, Top: 33, Bottom: 62}
	f := newVisionImageFilter(filterOn)
	rasterOnly := newVisionImageFilter(filterOn)
	for page := 0; page < 4; page++ {
		pos := box
		pos.PageNumbers = []int{page}
		pages := map[int]image.Image{page: drawTestPage(box, page, barsLogo)}
		positions := []deepdoctype.Position{pos}
		raster := util.CropSectionPositionsRasterLimited(positions, pages, deepdoctype.DlaScale, maxVLMCropPixels)
		core := visionCoreCrop(positions, pages, deepdoctype.DlaScale)
		if raster == nil || core == nil {
			t.Fatalf("page %d: raster or core crop missing", page)
		}
		want := visionSkipRepeat
		if page == 0 {
			want = visionSend
		}
		if got := f.check(&visionImage{Raster: raster, Core: core}); got != want {
			t.Errorf("page %d: core check = %v, want %v", page, got, want)
		}
		// The crop sent to the model carries page context, so on its own it
		// does not repeat; this is why the core region is compared.
		if page > 0 && rasterOnly.check(&visionImage{Raster: raster}) == visionSkipRepeat {
			t.Errorf("page %d: context crop matched; test pages are too similar", page)
		}
		if page == 0 {
			rasterOnly.check(&visionImage{Raster: raster})
		}
	}
	// A different logo in the same place is still described.
	pages := map[int]image.Image{9: drawTestPage(box, 1, ringLogo)}
	pos := box
	pos.PageNumbers = []int{9}
	core := visionCoreCrop([]deepdoctype.Position{pos}, pages, deepdoctype.DlaScale)
	if got := f.check(&visionImage{Core: core}); got != visionSend {
		t.Errorf("different logo = %v, want send", got)
	}
}

func TestVisionCoreCrop_OnlySinglePage(t *testing.T) {
	pages := map[int]image.Image{0: image.NewRGBA(image.Rect(0, 0, 300, 300)), 1: image.NewRGBA(image.Rect(0, 0, 300, 300))}
	a := deepdoctype.Position{PageNumbers: []int{0}, Left: 10, Right: 50, Top: 10, Bottom: 40}
	b := deepdoctype.Position{PageNumbers: []int{0}, Left: 20, Right: 80, Top: 30, Bottom: 60}
	if core := visionCoreCrop([]deepdoctype.Position{a, b}, pages, 2); core == nil || core.Bounds().Dx() != 140 || core.Bounds().Dy() != 100 {
		t.Errorf("same-page union = %v, want 140x100", core)
	}
	c := deepdoctype.Position{PageNumbers: []int{1}, Left: 10, Right: 50, Top: 10, Bottom: 40}
	if core := visionCoreCrop([]deepdoctype.Position{a, c}, pages, 2); core != nil {
		t.Error("positions on two pages should fall back to the full crop")
	}
	spanning := deepdoctype.Position{PageNumbers: []int{0, 1}, Left: 10, Right: 50, Top: 10, Bottom: 40}
	if core := visionCoreCrop([]deepdoctype.Position{spanning}, pages, 2); core != nil {
		t.Error("a page-spanning position should fall back to the full crop")
	}
}
