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
