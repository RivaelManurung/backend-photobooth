package services

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"backendphotobooth/models"

	"github.com/disintegration/imaging"
	"github.com/fogleman/gg"
	"github.com/google/uuid"
)

type TemplateProcessor struct {
	outputDir string
	fontCache map[string]string
	fontMu    sync.RWMutex
}

func NewTemplateProcessor(outputDir string) *TemplateProcessor {
	// Create output directory if not exists
	_ = os.MkdirAll(outputDir, 0755)

	return &TemplateProcessor{
		outputDir: outputDir,
		fontCache: make(map[string]string),
	}
}

// ApplyTemplate applies user photos to a template
func (tp *TemplateProcessor) ApplyTemplate(template *models.Template, userPhotoPaths []string, metadata map[string]string) (string, error) {
	if tp == nil {
		return "", fmt.Errorf("template processor is not initialized")
	}
	if template == nil {
		return "", fmt.Errorf("template is required")
	}
	if template.BackgroundURL == "" {
		return "", fmt.Errorf("template background URL is required")
	}
	if template.Width <= 0 || template.Height <= 0 {
		return "", fmt.Errorf("template dimensions must be positive")
	}

	// 1. Parse template configuration
	var photoZones []models.PhotoZone
	if err := json.Unmarshal([]byte(template.PhotoZones), &photoZones); err != nil {
		return "", fmt.Errorf("failed to parse photo zones: %w", err)
	}

	var textElements []models.TextElement
	if template.TextElements != "" {
		if err := json.Unmarshal([]byte(template.TextElements), &textElements); err != nil {
			return "", fmt.Errorf("failed to parse text elements: %w", err)
		}
	}

	// 2. Load background image
	background, err := tp.loadImage(template.BackgroundURL)
	if err != nil {
		return "", fmt.Errorf("failed to load background: %w", err)
	}

	// 3. Create canvas with template dimensions
	canvas := imaging.New(template.Width, template.Height, color.White)

	// 4. Draw background
	canvas = imaging.Paste(canvas, background, image.Pt(0, 0))

	// 5. Process and overlay each user photo
	for i, zone := range photoZones {
		if i >= len(userPhotoPaths) {
			break
		}

		// Load user photo
		userPhoto, err := tp.loadImage(userPhotoPaths[i])
		if err != nil {
			continue
		}

		// Process photo for this zone
		processedPhoto, err := tp.processPhotoForZone(userPhoto, zone)
		if err != nil {
			return "", fmt.Errorf("failed to process photo for zone %d: %w", i, err)
		}

		// Overlay on canvas
		canvas = imaging.Paste(canvas, processedPhoto, image.Pt(int(zone.X), int(zone.Y)))
	}

	// 6. Add text elements
	if len(textElements) > 0 {
		canvasWithText, err := tp.addTextElements(canvas, textElements, metadata)
		if err != nil {
			return "", fmt.Errorf("failed to add text elements: %w", err)
		}
		canvas = imaging.Clone(canvasWithText)
	}

	// 7. Save final image
	outputPath := filepath.Join(tp.outputDir, fmt.Sprintf("%s.png", uuid.New().String()))
	if err := tp.saveImage(canvas, outputPath); err != nil {
		return "", fmt.Errorf("failed to save image: %w", err)
	}

	return outputPath, nil
}

// processPhotoForZone resizes and applies effects to photo for specific zone
func (tp *TemplateProcessor) processPhotoForZone(photo image.Image, zone models.PhotoZone) (image.Image, error) {
	if zone.Width <= 0 || zone.Height <= 0 {
		return image.NewRGBA(image.Rect(0, 0, 0, 0)), nil
	}
	if photo == nil {
		return image.NewRGBA(image.Rect(0, 0, int(zone.Width), int(zone.Height))), nil
	}

	// 1. Resize to fit zone
	resized := imaging.Fill(photo, int(zone.Width), int(zone.Height), imaging.Center, imaging.Lanczos)

	// 2. Apply rotation if needed
	if zone.Rotation != 0 {
		resized = imaging.Rotate(resized, zone.Rotation, color.Transparent)
	}

	// 3. Apply rounded corners
	if zone.Effects.Rounded > 0 {
		rounded := tp.roundCorners(resized, zone.Effects.Rounded)
		resized = imaging.Clone(rounded)
	}

	// 4. Apply border
	if zone.Border.Width > 0 {
		bordered, err := tp.addBorder(resized, zone.Border)
		if err != nil {
			return nil, fmt.Errorf("failed to apply border: %w", err)
		}
		resized = imaging.Clone(bordered)
	}

	// 5. Apply shadow
	if zone.Effects.Shadow {
		shadowed := tp.addShadow(resized, 10, 10, 5)
		resized = imaging.Clone(shadowed)
	}

	// 6. Apply opacity
	if zone.Effects.Opacity > 0 && zone.Effects.Opacity < 1 {
		opaque := tp.adjustOpacity(resized, zone.Effects.Opacity)
		resized = imaging.Clone(opaque)
	}

	return resized, nil
}

// addTextElements adds text to the canvas
func (tp *TemplateProcessor) addTextElements(canvas image.Image, textElements []models.TextElement, metadata map[string]string) (image.Image, error) {
	dc := gg.NewContextForImage(canvas)

	for _, elem := range textElements {
		// Replace variables in content
		content := tp.replaceVariables(elem.Content, metadata)
		if strings.TrimSpace(content) == "" {
			continue
		}

		// Resolve font path
		fontPath, err := tp.findFont(elem.Font.Family)
		if err != nil {
			return nil, fmt.Errorf("cannot resolve font for family %q (content: %q): %w", elem.Font.Family, content, err)
		}

		// Load font
		if err := dc.LoadFontFace(fontPath, float64(elem.Font.Size)); err != nil {
			return nil, fmt.Errorf("cannot load font face %q for text element %q: %w", fontPath, content, err)
		}

		// Set color
		c, err := tp.hexToColor(elem.Font.Color)
		if err != nil {
			return nil, fmt.Errorf("invalid font color %q for text element %q: %w", elem.Font.Color, content, err)
		}
		dc.SetColor(c)

		// Draw text
		switch elem.Align {
		case "center":
			dc.DrawStringAnchored(content, elem.X, elem.Y, 0.5, 0.5)
		case "right":
			dc.DrawStringAnchored(content, elem.X, elem.Y, 1, 0.5)
		default: // left
			dc.DrawStringAnchored(content, elem.X, elem.Y, 0, 0.5)
		}
	}

	return dc.Image(), nil
}

// roundCorners applies rounded corners to image
func (tp *TemplateProcessor) roundCorners(img image.Image, radius int) image.Image {
	if img == nil {
		return nil
	}
	if radius <= 0 {
		return img
	}

	bounds := img.Bounds()
	if bounds.Empty() {
		return image.NewRGBA(image.Rect(0, 0, 0, 0))
	}

	mask := image.NewAlpha(bounds)

	dc := gg.NewContext(bounds.Dx(), bounds.Dy())
	dc.DrawRoundedRectangle(0, 0, float64(bounds.Dx()), float64(bounds.Dy()), float64(radius))
	dc.Fill()

	// Copy the alpha channel from the rendered rounded rectangle into the
	// dedicated alpha mask. Using draw.DrawMask with dc.Image() as both
	// source and mask squares alpha values at anti-aliased edges, causing
	// incorrect feathering. draw.Draw extracts the alpha correctly.
	draw.Draw(mask, bounds, dc.Image(), image.Point{}, draw.Src)

	result := image.NewRGBA(bounds)
	draw.DrawMask(result, bounds, img, image.Point{}, mask, image.Point{}, draw.Over)

	return result
}

// addBorder adds border to image
func (tp *TemplateProcessor) addBorder(img image.Image, border models.Border) (image.Image, error) {
	if img == nil {
		return nil, fmt.Errorf("image is required")
	}
	if border.Width <= 0 {
		return img, nil
	}

	bounds := img.Bounds()
	newWidth := bounds.Dx() + border.Width*2
	newHeight := bounds.Dy() + border.Width*2

	borderColor, err := tp.hexToColor(border.Color)
	if err != nil {
		return nil, fmt.Errorf("invalid border color %q: %w", border.Color, err)
	}

	bordered := imaging.New(newWidth, newHeight, borderColor)
	bordered = imaging.Paste(bordered, img, image.Pt(border.Width, border.Width))

	return bordered, nil
}

// addShadow adds drop shadow to image
func (tp *TemplateProcessor) addShadow(img image.Image, offsetX, offsetY, blur int) image.Image {
	if img == nil {
		return nil
	}
	if blur < 0 {
		blur = 0
	}
	if offsetX < 0 {
		offsetX = 0
	}
	if offsetY < 0 {
		offsetY = 0
	}

	bounds := img.Bounds()
	shadow := imaging.New(bounds.Dx()+offsetX+blur*2, bounds.Dy()+offsetY+blur*2, color.Transparent)

	// Create shadow
	shadowImg := imaging.New(bounds.Dx(), bounds.Dy(), color.RGBA{0, 0, 0, 100})
	shadowImg = imaging.Blur(shadowImg, float64(blur))

	// Paste shadow
	shadow = imaging.Paste(shadow, shadowImg, image.Pt(offsetX+blur, offsetY+blur))

	// Paste original image
	shadow = imaging.Paste(shadow, img, image.Pt(blur, blur))

	return shadow
}

// adjustOpacity adjusts image opacity
func (tp *TemplateProcessor) adjustOpacity(img image.Image, opacity float64) image.Image {
	if img == nil {
		return nil
	}
	if opacity <= 0 {
		return image.NewRGBA(img.Bounds())
	}
	if opacity >= 1 {
		return img
	}

	bounds := img.Bounds()
	result := image.NewRGBA(bounds)

	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r, g, b, a := img.At(x, y).RGBA()
			result.Set(x, y, color.RGBA{
				R: uint8(r >> 8),
				G: uint8(g >> 8),
				B: uint8(b >> 8),
				A: uint8(float64(a>>8) * opacity),
			})
		}
	}

	return result
}

// loadImage loads image from file path or URL
func (tp *TemplateProcessor) loadImage(path string) (image.Image, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	img, _, err := image.Decode(file)
	return img, err
}

// saveImage saves image to file
func (tp *TemplateProcessor) saveImage(img image.Image, path string) error {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer file.Close()

	// Save as PNG for best quality
	return png.Encode(file, img)
}

// replaceVariables replaces template variables with actual values
func (tp *TemplateProcessor) replaceVariables(content string, metadata map[string]string) string {
	// Replace {{date}} with current date
	content = strings.ReplaceAll(content, "{{date}}", time.Now().Format("2006-01-02"))

	// Replace {{time}} with current time
	content = strings.ReplaceAll(content, "{{time}}", time.Now().Format("15:04:05"))

	// Replace {{datetime}} with current datetime
	content = strings.ReplaceAll(content, "{{datetime}}", time.Now().Format("2006-01-02 15:04:05"))

	// Replace custom metadata
	for key, value := range metadata {
		placeholder := fmt.Sprintf("{{%s}}", key)
		content = strings.ReplaceAll(content, placeholder, value)
	}

	return content
}

// hexToColor converts hex color to color.Color.
// Supported formats are "#RGB" and "#RRGGBB". It returns an error for empty,
// malformed, or unsupported input instead of silently falling back to black.
func (tp *TemplateProcessor) hexToColor(hex string) (color.Color, error) {
	hex = strings.TrimSpace(hex)
	if hex == "" {
		return nil, fmt.Errorf("color hex string is empty")
	}

	var r, g, b uint8

	if len(hex) == 7 && hex[0] == '#' {
		if _, err := fmt.Sscanf(hex, "#%02x%02x%02x", &r, &g, &b); err == nil {
			return color.RGBA{R: r, G: g, B: b, A: 255}, nil
		}
		return nil, fmt.Errorf("invalid 6-digit hex color %q", hex)
	}

	if len(hex) == 4 && hex[0] == '#' {
		if _, err := fmt.Sscanf(hex, "#%1x%1x%1x", &r, &g, &b); err == nil {
			return color.RGBA{R: r * 17, G: g * 17, B: b * 17, A: 255}, nil
		}
		return nil, fmt.Errorf("invalid 3-digit hex color %q", hex)
	}

	return nil, fmt.Errorf("unsupported hex color format %q (expected #RGB or #RRGGBB)", hex)
}

// findFont searches for a usable font file on the system, caches the result,
// and returns an error if no font can be found.
func (tp *TemplateProcessor) findFont(family string) (string, error) {
	tp.fontMu.RLock()
	cached, ok := tp.fontCache[family]
	tp.fontMu.RUnlock()
	if ok {
		if cached == "" {
			return "", fmt.Errorf("font not found for family %q", family)
		}
		return cached, nil
	}

	// Fast path: known exact paths for common families.
	candidates := map[string][]string{
		"Geist": {
			"/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
			"/usr/share/fonts/TTF/DejaVuSans.ttf",
			"/usr/share/fonts/dejavu/DejaVuSans.ttf",
			"/usr/local/share/fonts/DejaVuSans.ttf",
			"/System/Library/Fonts/Helvetica.ttc",
			"/Library/Fonts/Arial.ttf",
			`C:\Windows\Fonts\arial.ttf`,
		},
		"Arial": {
			"/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
			"/usr/share/fonts/TTF/DejaVuSans.ttf",
			"/usr/share/fonts/dejavu/DejaVuSans.ttf",
			"/usr/local/share/fonts/DejaVuSans.ttf",
			"/System/Library/Fonts/Helvetica.ttc",
			"/Library/Fonts/Arial.ttf",
			`C:\Windows\Fonts\arial.ttf`,
		},
		"Helvetica": {
			"/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
			"/usr/share/fonts/TTF/DejaVuSans.ttf",
			"/usr/share/fonts/dejavu/DejaVuSans.ttf",
			"/usr/local/share/fonts/DejaVuSans.ttf",
			"/System/Library/Fonts/Helvetica.ttc",
			"/Library/Fonts/Arial.ttf",
			`C:\Windows\Fonts\arial.ttf`,
		},
		"Times": {
			"/usr/share/fonts/truetype/dejavu/DejaVuSerif.ttf",
			"/usr/share/fonts/TTF/DejaVuSerif.ttf",
			"/usr/share/fonts/dejavu/DejaVuSerif.ttf",
			"/usr/local/share/fonts/DejaVuSerif.ttf",
			"/System/Library/Fonts/Times.ttc",
			"/Library/Fonts/Times New Roman.ttf",
			`C:\Windows\Fonts\times.ttf`,
		},
	}

	paths := candidates[family]
	if paths == nil {
		paths = candidates["Geist"]
	}

	for _, p := range paths {
		if _, err := os.Stat(p); err == nil {
			tp.fontMu.Lock()
			tp.fontCache[family] = p
			tp.fontMu.Unlock()
			return p, nil
		}
	}

	// Slow path: scan common system font directories.
	dirs := []string{
		"/usr/share/fonts/truetype/dejavu/",
		"/usr/share/fonts/TTF/",
		"/usr/share/fonts/dejavu/",
		"/usr/local/share/fonts/",
		"/usr/share/fonts/truetype/liberation/",
		"/usr/share/fonts/truetype/freefont/",
		"/usr/share/fonts/truetype/noto/",
		"/usr/share/fonts/truetype/msttcorefonts/",
		"/System/Library/Fonts/",
		"/Library/Fonts/",
		`C:\Windows\Fonts\`,
	}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, ".fonts"))
		dirs = append(dirs, filepath.Join(home, "Library", "Fonts"))
	}

	patterns := map[string][]string{
		"Geist":     {"DejaVuSans", "FreeSans", "LiberationSans", "NotoSans", "Arial", "Helvetica"},
		"Arial":     {"DejaVuSans", "FreeSans", "LiberationSans", "NotoSans", "Arial", "Helvetica"},
		"Helvetica": {"DejaVuSans", "FreeSans", "LiberationSans", "NotoSans", "Arial", "Helvetica"},
		"Times":     {"DejaVuSerif", "FreeSerif", "LiberationSerif", "NotoSerif", "Times"},
	}
	searchPatterns := patterns[family]
	if searchPatterns == nil {
		searchPatterns = patterns["Geist"]
	}

	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			name := entry.Name()
			ext := strings.ToLower(filepath.Ext(name))
			if ext != ".ttf" && ext != ".ttc" && ext != ".otf" {
				continue
			}
			lowerName := strings.ToLower(name)
			for _, pattern := range searchPatterns {
				if strings.Contains(lowerName, strings.ToLower(pattern)) {
					p := filepath.Join(dir, name)
					tp.fontMu.Lock()
					tp.fontCache[family] = p
					tp.fontMu.Unlock()
					return p, nil
				}
			}
		}
	}

	// Last resort: any usable font file in the searched directories.
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			name := entry.Name()
			ext := strings.ToLower(filepath.Ext(name))
			if ext != ".ttf" && ext != ".ttc" && ext != ".otf" {
				continue
			}
			p := filepath.Join(dir, name)
			tp.fontMu.Lock()
			tp.fontCache[family] = p
			tp.fontMu.Unlock()
			return p, nil
		}
	}

	tp.fontMu.Lock()
	tp.fontCache[family] = ""
	tp.fontMu.Unlock()
	return "", fmt.Errorf("no usable system font found for family %q", family)
}

// GenerateThumbnail generates thumbnail from template background
func (tp *TemplateProcessor) GenerateThumbnail(backgroundPath string, width, height int) (string, error) {
	if tp == nil {
		return "", fmt.Errorf("template processor is not initialized")
	}
	if backgroundPath == "" {
		return "", fmt.Errorf("background path is required")
	}
	if width <= 0 || height <= 0 {
		return "", fmt.Errorf("thumbnail dimensions must be positive")
	}

	img, err := tp.loadImage(backgroundPath)
	if err != nil {
		return "", err
	}

	thumbnail := imaging.Fit(img, width, height, imaging.Lanczos)

	outputPath := filepath.Join(tp.outputDir, fmt.Sprintf("thumb_%s.jpg", uuid.New().String()))

	file, err := os.Create(outputPath)
	if err != nil {
		return "", err
	}
	defer file.Close()

	if err := jpeg.Encode(file, thumbnail, &jpeg.Options{Quality: 85}); err != nil {
		return "", err
	}

	return outputPath, nil
}
