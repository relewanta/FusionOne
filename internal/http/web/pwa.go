package web

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	"image/png"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const (
	pwaAccount = "account"
	pwaAdmin   = "admin"
	maxLogoDim = 4096
)

type pwaManifest struct {
	ID              string            `json:"id"`
	Name            string            `json:"name"`
	ShortName       string            `json:"short_name"`
	Description     string            `json:"description"`
	StartURL        string            `json:"start_url"`
	Scope           string            `json:"scope"`
	Display         string            `json:"display"`
	ThemeColor      string            `json:"theme_color"`
	BackgroundColor string            `json:"background_color"`
	Icons           []pwaManifestIcon `json:"icons"`
}

type pwaManifestIcon struct {
	Src     string `json:"src"`
	Sizes   string `json:"sizes"`
	Type    string `json:"type"`
	Purpose string `json:"purpose"`
}

// HandlePWAManifest serves public install metadata. It contains only the
// public brand and fixed application paths; no user, session or service data.
func (h *Handler) HandlePWAManifest(w http.ResponseWriter, r *http.Request) {
	app := r.URL.Query().Get("app")
	if app != pwaAdmin && app != pwaAccount {
		http.Error(w, "Unknown application", http.StatusBadRequest)
		return
	}
	name, logoVersion := "Fusion R1 — Админка", "admin-r1"
	if app == pwaAccount {
		if h.repo == nil || h.repo.Settings == nil {
			http.Error(w, "Application settings unavailable", http.StatusServiceUnavailable)
			return
		}
		configured, err := h.repo.Settings.Get(r.Context(), "app_name")
		if err != nil && err != sql.ErrNoRows {
			http.Error(w, "Application settings unavailable", http.StatusServiceUnavailable)
			return
		}
		if value := strings.TrimSpace(configured); value != "" {
			name = value
		} else {
			name = "Калитка VPN"
		}
		logo, err := h.repo.Settings.Get(r.Context(), "app_logo")
		if err != nil && err != sql.ErrNoRows {
			http.Error(w, "Application settings unavailable", http.StatusServiceUnavailable)
			return
		}
		sum := sha256.Sum256([]byte(name + "\x00" + logo))
		logoVersion = hex.EncodeToString(sum[:8])
	}
	dark := r.URL.Query().Get("theme") != "light"
	background, theme := "#f6f7fb", "#f6f7fb"
	if dark {
		background, theme = "#09090b", "#09090b"
	}
	if app == pwaAdmin {
		background, theme = "#111522", "#111522"
		if !dark {
			background, theme = "#f3f5fa", "#f3f5fa"
		}
	}
	icons := make([]pwaManifestIcon, 0, 4)
	for _, size := range []int{192, 512} {
		for _, purpose := range []string{"any", "maskable"} {
			src := fmt.Sprintf("/api/web/pwa/icon?app=%s&size=%d&purpose=%s&v=%s", app, size, purpose, logoVersion)
			icons = append(icons, pwaManifestIcon{Src: src, Sizes: fmt.Sprintf("%dx%d", size, size), Type: "image/png", Purpose: purpose})
		}
	}
	manifest := pwaManifest{Display: "standalone", ThemeColor: theme, BackgroundColor: background, Icons: icons}
	if app == pwaAdmin {
		manifest.ID, manifest.Name, manifest.ShortName = "/admin", "Fusion R1 — Админка", "Fusion"
		manifest.Description, manifest.StartURL, manifest.Scope = "Административная панель Fusion R1", "/admin", "/admin"
	} else {
		manifest.ID, manifest.Name = "/dashboard", name
		manifest.ShortName = shortPWAName(name)
		manifest.Description, manifest.StartURL, manifest.Scope = "Личный кабинет VPN-сервиса", "/dashboard?section=overview", "/dashboard"
	}
	body, err := json.Marshal(manifest)
	if err != nil {
		http.Error(w, "Manifest unavailable", http.StatusInternalServerError)
		return
	}
	sum := sha256.Sum256(body)
	etag := `"` + hex.EncodeToString(sum[:]) + `"`
	w.Header().Set("Content-Type", "application/manifest+json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, must-revalidate")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	_, _ = w.Write(body)
}

func shortPWAName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "Кабинет"
	}
	runes := []rune(name)
	if len(runes) > 16 {
		runes = runes[:16]
	}
	return string(runes)
}

// HandlePWAIcon returns a square public PNG with a safe central mark. Only
// bounded 180/192/512 outputs are accepted. The configured logo is read-only.
func (h *Handler) HandlePWAIcon(w http.ResponseWriter, r *http.Request) {
	app := r.URL.Query().Get("app")
	size := 0
	switch r.URL.Query().Get("size") {
	case "180":
		size = 180
	case "192":
		size = 192
	case "512":
		size = 512
	}
	purpose := r.URL.Query().Get("purpose")
	if purpose == "" {
		purpose = "any"
	}
	if (app != pwaAdmin && app != pwaAccount) || size == 0 || (purpose != "any" && purpose != "maskable") {
		http.Error(w, "Invalid icon request", http.StatusBadRequest)
		return
	}
	var icon *image.NRGBA
	if app == pwaAdmin {
		icon = drawAdminIcon(size, purpose == "maskable")
	} else {
		logo, err := h.accountLogo(r.Context())
		if err != nil {
			http.Error(w, "Application logo unavailable", http.StatusServiceUnavailable)
			return
		}
		icon = drawBrandedIcon(logo.image, size, purpose == "maskable")
	}
	var output bytes.Buffer
	if err := png.Encode(&output, icon); err != nil {
		http.Error(w, "Icon unavailable", http.StatusInternalServerError)
		return
	}
	sum := sha256.Sum256(output.Bytes())
	etag := `"` + hex.EncodeToString(sum[:]) + `"`
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if size == 180 || app == pwaAccount && r.URL.Query().Get("v") == "" {
		// Apple Home Screen icons and unversioned account icons must track the
		// owner's current public brand when browsers refresh the app metadata.
		w.Header().Set("Cache-Control", "no-cache, must-revalidate")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	w.Header().Set("ETag", etag)
	w.Header().Set("Vary", "Accept-Encoding")
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	_, _ = w.Write(output.Bytes())
}

type brandedLogo struct {
	image image.Image
}

func (h *Handler) accountLogo(ctx context.Context) (brandedLogo, error) {
	var raw []byte
	if h.repo != nil && h.repo.Settings != nil {
		encoded, err := h.repo.Settings.Get(ctx, "app_logo")
		if err != nil && err != sql.ErrNoRows {
			return brandedLogo{}, err
		}
		if encoded != "" {
			decoded, decodeErr := base64.StdEncoding.DecodeString(encoded)
			if decodeErr == nil && len(decoded) <= 5*1024*1024 {
				raw = decoded
			}
		}
	}
	if len(raw) == 0 {
		for _, candidate := range []string{filepath.Join("static", "logo.png"), filepath.Join("..", "..", "static", "logo.png")} {
			if data, err := os.ReadFile(candidate); err == nil && len(data) <= 5*1024*1024 {
				raw = data
				break
			}
		}
	}
	if len(raw) == 0 {
		return brandedLogo{}, fmt.Errorf("public logo unavailable")
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "png" && format != "jpeg") || config.Width < 1 || config.Height < 1 || config.Width > maxLogoDim || config.Height > maxLogoDim || int64(config.Width)*int64(config.Height) > 16*1024*1024 {
		return brandedLogo{}, fmt.Errorf("invalid public logo")
	}
	img, decodedFormat, err := image.Decode(bytes.NewReader(raw))
	if err != nil || decodedFormat != format {
		return brandedLogo{}, fmt.Errorf("invalid public logo")
	}
	return brandedLogo{image: img}, nil
}

func drawBrandedIcon(src image.Image, size int, maskable bool) *image.NRGBA {
	background := color.NRGBA{R: 9, G: 9, B: 11, A: 255}
	dst := image.NewNRGBA(image.Rect(0, 0, size, size))
	fillIconBackground(dst, background)
	content := 0.78
	if maskable {
		content = 0.58
	}
	bounds := src.Bounds()
	scale := math.Min(float64(size)*content/float64(bounds.Dx()), float64(size)*content/float64(bounds.Dy()))
	w := max(1, int(math.Round(float64(bounds.Dx())*scale)))
	h := max(1, int(math.Round(float64(bounds.Dy())*scale)))
	x0, y0 := (size-w)/2, (size-h)/2
	for y := 0; y < h; y++ {
		sy := float64(bounds.Min.Y) + (float64(y)+0.5)*float64(bounds.Dy())/float64(h) - 0.5
		for x := 0; x < w; x++ {
			sx := float64(bounds.Min.X) + (float64(x)+0.5)*float64(bounds.Dx())/float64(w) - 0.5
			c := bilinearColor(src, sx, sy)
			alpha := float64(c.A) / 255
			dst.SetNRGBA(x0+x, y0+y, color.NRGBA{
				R: uint8(math.Round(float64(c.R)*alpha + float64(background.R)*(1-alpha))),
				G: uint8(math.Round(float64(c.G)*alpha + float64(background.G)*(1-alpha))),
				B: uint8(math.Round(float64(c.B)*alpha + float64(background.B)*(1-alpha))), A: 255,
			})
		}
	}
	return dst
}

func bilinearColor(src image.Image, x, y float64) color.NRGBA {
	b := src.Bounds()
	x0, y0 := int(math.Floor(x)), int(math.Floor(y))
	x1, y1 := min(x0+1, b.Max.X-1), min(y0+1, b.Max.Y-1)
	x0, y0 = max(x0, b.Min.X), max(y0, b.Min.Y)
	dx, dy := x-math.Floor(x), y-math.Floor(y)
	c00 := color.NRGBAModel.Convert(src.At(x0, y0)).(color.NRGBA)
	c10 := color.NRGBAModel.Convert(src.At(x1, y0)).(color.NRGBA)
	c01 := color.NRGBAModel.Convert(src.At(x0, y1)).(color.NRGBA)
	c11 := color.NRGBAModel.Convert(src.At(x1, y1)).(color.NRGBA)
	blend := func(a, b, c, d uint8) uint8 {
		top := float64(a)*(1-dx) + float64(b)*dx
		bottom := float64(c)*(1-dx) + float64(d)*dx
		return uint8(math.Round(top*(1-dy) + bottom*dy))
	}
	return color.NRGBA{R: blend(c00.R, c10.R, c01.R, c11.R), G: blend(c00.G, c10.G, c01.G, c11.G), B: blend(c00.B, c10.B, c01.B, c11.B), A: blend(c00.A, c10.A, c01.A, c11.A)}
}

func fillIconBackground(dst *image.NRGBA, c color.NRGBA) {
	for y := 0; y < dst.Rect.Dy(); y++ {
		for x := 0; x < dst.Rect.Dx(); x++ {
			dst.SetNRGBA(x, y, c)
		}
	}
}

func drawAdminIcon(size int, maskable bool) *image.NRGBA {
	background := color.NRGBA{R: 17, G: 21, B: 34, A: 255}
	dst := image.NewNRGBA(image.Rect(0, 0, size, size))
	fillIconBackground(dst, background)
	content := 0.78
	if maskable {
		content = 0.58
	}
	offset := (1 - content) / 2
	poly := [][2]float64{{.5, .12}, {.82, .24}, {.79, .58}, {.68, .76}, {.5, .89}, {.32, .76}, {.21, .58}, {.18, .24}}
	shield := color.NRGBA{R: 99, G: 102, B: 241, A: 255}
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			nx := (float64(x)/float64(size) - offset) / content
			ny := (float64(y)/float64(size) - offset) / content
			if insidePolygon(nx, ny, poly) {
				dst.SetNRGBA(x, y, shield)
			}
		}
	}
	// Bright check mark distinguishes the administrative app at a glance.
	check := [][2]float64{{.34, .50}, {.45, .61}, {.67, .38}}
	stroke := .034 * content * float64(size)
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			for i := 0; i < len(check)-1; i++ {
				ax := (offset + check[i][0]*content) * float64(size)
				ay := (offset + check[i][1]*content) * float64(size)
				bx := (offset + check[i+1][0]*content) * float64(size)
				by := (offset + check[i+1][1]*content) * float64(size)
				if distanceToSegment(float64(x)+.5, float64(y)+.5, ax, ay, bx, by) <= stroke {
					dst.SetNRGBA(x, y, color.NRGBA{R: 224, G: 231, B: 255, A: 255})
					break
				}
			}
		}
	}
	return dst
}

func insidePolygon(x, y float64, polygon [][2]float64) bool {
	inside := false
	for i, j := 0, len(polygon)-1; i < len(polygon); j, i = i, i+1 {
		xi, yi := polygon[i][0], polygon[i][1]
		xj, yj := polygon[j][0], polygon[j][1]
		if (yi > y) != (yj > y) && x < (xj-xi)*(y-yi)/(yj-yi)+xi {
			inside = !inside
		}
	}
	return inside
}

func distanceToSegment(px, py, ax, ay, bx, by float64) float64 {
	dx, dy := bx-ax, by-ay
	length := dx*dx + dy*dy
	if length == 0 {
		return math.Hypot(px-ax, py-ay)
	}
	t := math.Max(0, math.Min(1, ((px-ax)*dx+(py-ay)*dy)/length))
	return math.Hypot(px-(ax+t*dx), py-(ay+t*dy))
}
