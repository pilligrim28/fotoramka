package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/ebitenutil"
	"github.com/hajimehoshi/ebiten/v2/inpututil"
	"golang.org/x/time/rate"
)

const (
	ScreenWidth  = 1920
	ScreenHeight = 1080
	DefaultDelay = 10
)

type DisplayMode int

const (
	ModeScaleToFit DisplayMode = iota
	ModeScaleToFill
	ModeCenter
	ModeStretch
)

type Config struct {
	SlideDelay     int         `json:"slide_delay"`
	ShowInfo       bool        `json:"show_info"`
	AutoUpdate     bool        `json:"auto_update"`
	RemoteSource   string      `json:"remote_source"`
	DownloadFolder string      `json:"download_folder"`
	Shuffle        bool        `json:"shuffle"`
	Loop           bool        `json:"loop"`
	PauseOnStart   bool        `json:"pause_on_start"`
	DisplayMode    DisplayMode `json:"display_mode"`
}

type AppLogger struct {
	*log.Logger
	logFile *os.File
}

type Metrics struct {
	StartTime    time.Time
	ImagesLoaded int
	MemoryUsage  uint64
	Uptime       time.Duration
	CacheHits    int64
	CacheMisses  int64
}

var (
	config      Config
	images      []*ebiten.Image
	imageNames  []string
	current     int
	lastSwitch  time.Time
	mu          sync.RWMutex
	isPlaying   bool = true
	isShuffled  bool = false
	playOrder   []int
	imageCache  sync.Map
	uploadLimiter = rate.NewLimiter(rate.Every(time.Minute), 5)
	logger      *AppLogger
	metrics     Metrics
)

func NewAppLogger() *AppLogger {
	logFile, err := os.OpenFile("photoframe.log", os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0666)
	if err != nil {
		log.Fatal("Не удалось открыть файл лога:", err)
	}
	
	multiWriter := io.MultiWriter(os.Stdout, logFile)
	return &AppLogger{
		Logger:  log.New(multiWriter, "PHOTOFRAME: ", log.Ldate|log.Ltime|log.Lshortfile),
		logFile: logFile,
	}
}

func (m *Metrics) Collect() {
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		for {
			<-ticker.C
			var memStats runtime.MemStats
			runtime.ReadMemStats(&memStats)
			m.MemoryUsage = memStats.Alloc
			m.Uptime = time.Since(m.StartTime)
		}
	}()
}

func init() {
	logger = NewAppLogger()
	metrics.StartTime = time.Now()
	metrics.Collect()
	
	loadConfig()
	if config.SlideDelay == 0 {
		config.SlideDelay = DefaultDelay
	}
	if config.DownloadFolder == "" {
		config.DownloadFolder = "./photos"
	}
	os.MkdirAll(config.DownloadFolder, 0755)
	
	loadImages()
	lastSwitch = time.Now()
	
	if config.PauseOnStart {
		isPlaying = false
	}
}

func loadConfig() {
	data, err := os.ReadFile("config.json")
	if err != nil {
		logger.Printf("config.json не найден, создаем стандартный")
		config = Config{
			SlideDelay:     DefaultDelay,
			ShowInfo:       true,
			AutoUpdate:     false,
			RemoteSource:   "",
			DownloadFolder: "./photos",
			Shuffle:        false,
			Loop:           true,
			PauseOnStart:   false,
			DisplayMode:    ModeScaleToFit,
		}
		saveConfig()
		return
	}
	if err := json.Unmarshal(data, &config); err != nil {
		logger.Printf("Ошибка парсинга config.json: %v, используем стандартные настройки", err)
		config = Config{
			SlideDelay:     DefaultDelay,
			ShowInfo:       true,
			AutoUpdate:     false,
			RemoteSource:   "",
			DownloadFolder: "./photos",
			Shuffle:        false,
			Loop:           true,
			PauseOnStart:   false,
			DisplayMode:    ModeScaleToFit,
		}
	}
}

func saveConfig() {
	data, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		logger.Printf("Ошибка сохранения конфига: %v", err)
		return
	}
	if err := os.WriteFile("config.json", data, 0644); err != nil {
		logger.Printf("Ошибка записи config.json: %v", err)
	}
}

func isValidImage(file []byte) bool {
	if len(file) < 12 {
		return false
	}
	
	switch {
	case bytes.HasPrefix(file, []byte{0xFF, 0xD8, 0xFF}): // JPEG
		return true
	case bytes.HasPrefix(file, []byte{0x89, 0x50, 0x4E, 0x47}): // PNG
		return true
	case bytes.HasPrefix(file, []byte{0x52, 0x49, 0x46, 0x46}) && 
		 bytes.HasPrefix(file[8:], []byte{0x57, 0x45, 0x42, 0x50}): // WEBP
		return true
	default:
		return false
	}
}

func loadImageFile(path string) (*ebiten.Image, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	img, _, err := image.Decode(file)
	if err != nil {
		return nil, err
	}

	return ebiten.NewImageFromImage(img), nil
}

func loadImages() {
	mu.Lock()
	defer mu.Unlock()

	images = nil
	imageNames = nil
	imageCache = sync.Map{}

	files, err := os.ReadDir(config.DownloadFolder)
	if err != nil {
		logger.Printf("Не удалось прочитать папку: %v", err)
		return
	}

	for _, f := range files {
		if f.IsDir() {
			continue
		}

		ext := strings.ToLower(filepath.Ext(f.Name()))
		if ext != ".jpg" && ext != ".jpeg" && ext != ".png" && ext != ".webp" {
			continue
		}

		path := filepath.Join(config.DownloadFolder, f.Name())
		img, err := loadImageFile(path)
		if err != nil {
			logger.Printf("Ошибка загрузки %s: %v", f.Name(), err)
			continue
		}

		images = append(images, img)
		imageNames = append(imageNames, f.Name())
	}

	metrics.ImagesLoaded = len(images)
	
	if len(images) == 0 {
		logger.Println("⚠️ Нет изображений. Загрузите фото в папку 'photos/'")
	} else {
		logger.Printf("Загружено %d изображений", len(images))
		preloadImages()
	}
	
	generatePlayOrder()
}

func generatePlayOrder() {
	playOrder = make([]int, len(images))
	for i := range playOrder {
		playOrder[i] = i
	}
	
	if config.Shuffle {
		shuffleSlice(playOrder)
		isShuffled = true
	} else {
		isShuffled = false
	}
}

func shuffleSlice(slice []int) {
	for i := len(slice) - 1; i > 0; i-- {
		j := time.Now().UnixNano() % int64(i+1)
		slice[i], slice[j] = slice[j], slice[i]
	}
}

func preloadImages() {
	go func() {
		for i := 0; i < len(images); i++ {
			nextIndex := (current + i) % len(images)
			_ = images[nextIndex].Bounds()
			time.Sleep(50 * time.Millisecond)
		}
	}()
}

func getScaledImage(img *ebiten.Image, scale float64) *ebiten.Image {
	cacheKey := fmt.Sprintf("%p_%.2f", img, scale)
	if cached, ok := imageCache.Load(cacheKey); ok {
		metrics.CacheHits++
		return cached.(*ebiten.Image)
	}
	
	bounds := img.Bounds()
	scaledW := int(float64(bounds.Dx()) * scale)
	scaledH := int(float64(bounds.Dy()) * scale)
	
	if scaledW <= 0 || scaledH <= 0 {
		return img
	}
	
	scaled := ebiten.NewImage(scaledW, scaledH)
	op := &ebiten.DrawImageOptions{}
	op.GeoM.Scale(scale, scale)
	scaled.DrawImage(img, op)
	
	imageCache.Store(cacheKey, scaled)
	metrics.CacheMisses++
	return scaled
}

func checkRemoteSource() {
	if !config.AutoUpdate || config.RemoteSource == "" {
		return
	}

	logger.Printf("Проверяем удаленный источник: %s", config.RemoteSource)

	resp, err := http.Get(config.RemoteSource)
	if err != nil {
		logger.Printf("Ошибка запроса к remote source: %v", err)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		logger.Printf("Remote source вернул статус: %d", resp.StatusCode)
		return
	}

	var urls []string
	if err := json.NewDecoder(resp.Body).Decode(&urls); err != nil {
		logger.Printf("Ошибка парсинга remote JSON: %v", err)
		return
	}

	for _, url := range urls {
		if !strings.HasSuffix(strings.ToLower(url), ".jpg") &&
			!strings.HasSuffix(strings.ToLower(url), ".jpeg") &&
			!strings.HasSuffix(strings.ToLower(url), ".png") &&
			!strings.HasSuffix(strings.ToLower(url), ".webp") {
			continue
		}

		filename := filepath.Base(url)
		path := filepath.Join(config.DownloadFolder, filename)

		if _, err := os.Stat(path); err == nil {
			continue
		}

		logger.Printf("Скачиваем: %s", url)
		res, err := http.Get(url)
		if err != nil {
			logger.Printf("Ошибка скачивания %s: %v", url, err)
			continue
		}
		defer res.Body.Close()

		if res.StatusCode != http.StatusOK {
			logger.Printf("Ошибка скачивания %s: статус %d", url, res.StatusCode)
			continue
		}

		fileData, err := io.ReadAll(res.Body)
		if err != nil {
			logger.Printf("Ошибка чтения данных: %v", err)
			continue
		}

		if !isValidImage(fileData) {
			logger.Printf("Файл %s не является валидным изображением", filename)
			continue
		}

		out, err := os.Create(path)
		if err != nil {
			logger.Printf("Ошибка создания файла: %v", err)
			continue
		}
		defer out.Close()

		if _, err := out.Write(fileData); err != nil {
			logger.Printf("Ошибка записи файла: %v", err)
			continue
		}

		logger.Printf("Успешно скачан: %s", filename)
	}

	loadImages()
}

func updateLoop() {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			checkRemoteSource()
		}
	}
}

type PhotoFrame struct{}

func (pf *PhotoFrame) Update() error {
	if inpututil.IsKeyJustPressed(ebiten.KeySpace) {
		isPlaying = !isPlaying
		if isPlaying {
			lastSwitch = time.Now()
		}
	}

	if inpututil.IsKeyJustPressed(ebiten.KeyArrowRight) {
		nextImage()
	} else if inpututil.IsKeyJustPressed(ebiten.KeyArrowLeft) {
		prevImage()
	} else if inpututil.IsKeyJustPressed(ebiten.KeyS) {
		toggleShuffle()
	}

	if isPlaying && len(images) > 0 {
		delay := time.Duration(config.SlideDelay) * time.Second
		if time.Since(lastSwitch) >= delay {
			nextImage()
		}
	}

	return nil
}

func nextImage() {
	mu.Lock()
	defer mu.Unlock()

	if len(images) == 0 {
		return
	}

	current = (current + 1) % len(images)
	lastSwitch = time.Now()
	logger.Printf("Следующее изображение: %d/%d", current+1, len(images))
}

func prevImage() {
	mu.Lock()
	defer mu.Unlock()

	if len(images) == 0 {
		return
	}

	current = (current - 1 + len(images)) % len(images)
	lastSwitch = time.Now()
	logger.Printf("Предыдущее изображение: %d/%d", current+1, len(images))
}

func toggleShuffle() {
	mu.Lock()
	defer mu.Unlock()

	config.Shuffle = !config.Shuffle
	generatePlayOrder()
	saveConfig()
	
	if config.Shuffle {
		logger.Println("Режим перемешивания включен")
	} else {
		logger.Println("Режим перемешивания выключен")
	}
}

func (pf *PhotoFrame) Draw(screen *ebiten.Image) {
	mu.RLock()
	defer mu.RUnlock()

	if len(images) == 0 {
		screen.Fill(color.RGBA{20, 20, 20, 255})
		ebitenutil.DebugPrint(screen, "Нет изображений. Загрузите фото в папку 'photos/' или используйте веб-интерфейс")
		return
	}

	img := images[current]
	op := &ebiten.DrawImageOptions{}

	switch config.DisplayMode {
	case ModeScaleToFit:
		applyScaleToFit(img, op)
	case ModeScaleToFill:
		applyScaleToFill(img, op)
	case ModeCenter:
		applyCenter(img, op)
	case ModeStretch:
		applyStretch(img, op)
	}

	screen.DrawImage(img, op)

	if config.ShowInfo {
		delay := time.Duration(config.SlideDelay) * time.Second
		elapsed := time.Since(lastSwitch)
		remaining := delay - elapsed
		if remaining < 0 {
			remaining = 0
		}

		status := "▶️"
		if !isPlaying {
			status = "⏸️"
		}

		info := fmt.Sprintf("%s %d/%d - %s (через: %.0fс)", 
			status, current+1, len(images), imageNames[current], remaining.Seconds())
		ebitenutil.DebugPrintAt(screen, info, 20, ScreenHeight-40)
	}
}

func applyScaleToFit(img *ebiten.Image, op *ebiten.DrawImageOptions) {
	imgW, imgH := float64(img.Bounds().Dx()), float64(img.Bounds().Dy())
	screenW, screenH := float64(ScreenWidth), float64(ScreenHeight)

	scaleX := screenW / imgW
	scaleY := screenH / imgH
	scale := scaleX
	if scaleY < scale {
		scale = scaleY
	}

	scaledW, scaledH := imgW*scale, imgH*scale
	x := (screenW - scaledW) / 2
	y := (screenH - scaledH) / 2

	op.GeoM.Scale(scale, scale)
	op.GeoM.Translate(x, y)
}

func applyScaleToFill(img *ebiten.Image, op *ebiten.DrawImageOptions) {
	imgW, imgH := float64(img.Bounds().Dx()), float64(img.Bounds().Dy())
	screenW, screenH := float64(ScreenWidth), float64(ScreenHeight)

	scaleX := screenW / imgW
	scaleY := screenH / imgH
	scale := scaleX
	if scaleY > scale {
		scale = scaleY
	}

	scaledW, scaledH := imgW*scale, imgH*scale
	x := (screenW - scaledW) / 2
	y := (screenH - scaledH) / 2

	op.GeoM.Scale(scale, scale)
	op.GeoM.Translate(x, y)
}

func applyCenter(img *ebiten.Image, op *ebiten.DrawImageOptions) {
	imgW, imgH := float64(img.Bounds().Dx()), float64(img.Bounds().Dy())
	screenW, screenH := float64(ScreenWidth), float64(ScreenHeight)

	x := (screenW - imgW) / 2
	y := (screenH - imgH) / 2

	op.GeoM.Translate(x, y)
}

func applyStretch(img *ebiten.Image, op *ebiten.DrawImageOptions) {
	imgW, imgH := float64(img.Bounds().Dx()), float64(img.Bounds().Dy())
	screenW, screenH := float64(ScreenWidth), float64(ScreenHeight)

	scaleX := screenW / imgW
	scaleY := screenH / imgH

	op.GeoM.Scale(scaleX, scaleY)
}

func (pf *PhotoFrame) Layout(outsideWidth, outsideHeight int) (int, int) {
	return ScreenWidth, ScreenHeight
}

func startHTTPServer() {
	mux := http.NewServeMux()
	mux.HandleFunc("/", serveIndex)
	mux.HandleFunc("/api/photos", servePhotos)
	mux.HandleFunc("/api/status", statusHandler)
	mux.HandleFunc("/api/control/play", controlPlayHandler)
	mux.HandleFunc("/api/control/pause", controlPauseHandler)
	mux.HandleFunc("/api/control/next", controlNextHandler)
	mux.HandleFunc("/api/control/prev", controlPrevHandler)
	mux.HandleFunc("/api/control/shuffle", controlShuffleHandler)
	mux.HandleFunc("/upload", uploadHandler)
	mux.HandleFunc("/config", configHandler)
	mux.Handle("/web/", http.StripPrefix("/web/", http.FileServer(http.Dir("./web"))))

	logger.Println("🌐 Веб-интерфейс доступен по адресу: http://localhost:8080")
	if err := http.ListenAndServe(":8080", mux); err != nil {
		logger.Fatalf("Ошибка HTTP сервера: %v", err)
	}
}

func main() {
	go startHTTPServer()

	if config.AutoUpdate && config.RemoteSource != "" {
		go updateLoop()
	}

	ebiten.SetWindowSize(ScreenWidth, ScreenHeight)
	ebiten.SetWindowTitle("PhotoFrame Pro")
	ebiten.SetWindowResizable(true)

	logger.Printf("Запуск слайд-шоу с задержкой: %d секунд", config.SlideDelay)
	logger.Printf("Загружено изображений: %d", len(images))
	logger.Printf("Режим перемешивания: %v", config.Shuffle)
	logger.Printf("Режим воспроизведения: %v", isPlaying)

	if err := ebiten.RunGame(&PhotoFrame{}); err != nil {
		logger.Fatal(err)
	}
}

func serveIndex(w http.ResponseWriter, r *http.Request) {
	http.ServeFile(w, r, "./web/index.html")
}

func servePhotos(w http.ResponseWriter, r *http.Request) {
	mu.RLock()
	defer mu.RUnlock()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(imageNames)
}

func statusHandler(w http.ResponseWriter, r *http.Request) {
	mu.RLock()
	defer mu.RUnlock()

	status := map[string]interface{}{
		"current_index":   current,
		"total_images":    len(images),
		"is_playing":      isPlaying,
		"is_shuffled":     isShuffled,
		"current_image":   imageNames[current],
		"time_remaining":  time.Until(lastSwitch.Add(time.Duration(config.SlideDelay) * time.Second)).Seconds(),
		"slide_delay":     config.SlideDelay,
		"memory_usage_mb": float64(metrics.MemoryUsage) / 1024 / 1024,
		"uptime_seconds":  metrics.Uptime.Seconds(),
		"cache_hits":      metrics.CacheHits,
		"cache_misses":    metrics.CacheMisses,
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(status)
}

func controlPlayHandler(w http.ResponseWriter, r *http.Request) {
	isPlaying = true
	lastSwitch = time.Now()
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]string{"status": "playing"})
}

func controlPauseHandler(w http.ResponseWriter, r *http.Request) {
	isPlaying = false
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]string{"status": "paused"})
}

func controlNextHandler(w http.ResponseWriter, r *http.Request) {
	nextImage()
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]string{"status": "next"})
}

func controlPrevHandler(w http.ResponseWriter, r *http.Request) {
	prevImage()
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]string{"status": "previous"})
}

func controlShuffleHandler(w http.ResponseWriter, r *http.Request) {
	toggleShuffle()
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"status": "shuffle_toggled",
		"shuffle": config.Shuffle,
	})
}

func withRetry(attempts int, delay time.Duration, fn func() error) error {
	var err error
	for i := 0; i < attempts; i++ {
		if err = fn(); err == nil {
			return nil
		}
		time.Sleep(delay)
	}
	return err
}

func uploadHandler(w http.ResponseWriter, r *http.Request) {
	if !uploadLimiter.Allow() {
		http.Error(w, "Слишком много запросов. Попробуйте через минуту.", http.StatusTooManyRequests)
		return
	}

	if r.Method != "POST" {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	err := withRetry(3, time.Second, func() error {
		r.ParseMultipartForm(10 << 20)

		file, handler, err := r.FormFile("photo")
		if err != nil {
			return err
		}
		defer file.Close()

		fileData, err := io.ReadAll(file)
		if err != nil {
			return err
		}

		if !isValidImage(fileData) {
			return fmt.Errorf("невалидное изображение")
		}

		ext := strings.ToLower(filepath.Ext(handler.Filename))
		if ext != ".jpg" && ext != ".jpeg" && ext != ".png" && ext != ".webp" {
			return fmt.Errorf("неподдерживаемый формат")
		}

		dstPath := filepath.Join(config.DownloadFolder, handler.Filename)
		out, err := os.Create(dstPath)
		if err != nil {
			return err
		}
		defer out.Close()

		if _, err := out.Write(fileData); err != nil {
			return err
		}

		return nil
	})

	if err != nil {
		http.Error(w, "Ошибка загрузки файла: "+err.Error(), http.StatusInternalServerError)
		return
	}

	loadImages()

	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "Файл успешно загружен!")
}

func configHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case "GET":
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(config)

	case "POST":
		var newConfig Config
		if err := json.NewDecoder(r.Body).Decode(&newConfig); err != nil {
			http.Error(w, "Ошибка парсинга JSON: "+err.Error(), http.StatusBadRequest)
			return
		}

		if newConfig.SlideDelay < 1 {
			newConfig.SlideDelay = 5
		}
		if newConfig.SlideDelay > 3600 {
			newConfig.SlideDelay = 3600
		}

		config = newConfig
		saveConfig()
		loadImages()

		logger.Printf("Конфигурация обновлена. Задержка: %d секунд", config.SlideDelay)

		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "Конфигурация сохранена")

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}