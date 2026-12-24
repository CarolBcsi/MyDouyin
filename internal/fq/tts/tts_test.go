// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

package tts

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func makeSilentWAV(sampleRate, numSamples int) []byte {
	dataSize := numSamples * 2 // 16-bit mono
	var buf bytes.Buffer
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(36+dataSize))
	buf.WriteString("WAVE")
	buf.WriteString("fmt ")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1)) // PCM
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1)) // mono
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate*2))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(2))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(16))
	buf.WriteString("data")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(dataSize))
	buf.Write(make([]byte, dataSize))
	return buf.Bytes()
}

type fakeProvider struct {
	id    string
	synth func(ctx context.Context, text, voice string) (AudioClip, error)
	calls atomic.Int32

	mu    sync.Mutex
	texts []string
}

func (f *fakeProvider) ID() string { return f.id }

func (f *fakeProvider) ListVoices(context.Context) ([]Voice, error) { return nil, nil }

func (f *fakeProvider) Synthesize(ctx context.Context, text, voice string) (AudioClip, error) {
	f.calls.Add(1)
	f.mu.Lock()
	f.texts = append(f.texts, text)
	f.mu.Unlock()
	if f.synth != nil {
		return f.synth(ctx, text, voice)
	}
	return AudioClip{Data: makeSilentWAV(22050, 100), Format: FormatWAV}, nil
}

func (f *fakeProvider) recordedTexts() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.texts...)
}

type fakePlayer struct {
	mu             sync.Mutex
	playing        bool
	closed         bool
	speed          float64
	volume         float64
	preservesPitch bool
	onEnd          func()
	clip           AudioClip
}

func (p *fakePlayer) Play()  { p.mu.Lock(); p.playing = true; p.mu.Unlock() }
func (p *fakePlayer) Pause() { p.mu.Lock(); p.playing = false; p.mu.Unlock() }
func (p *fakePlayer) Stop()  { p.mu.Lock(); p.playing = false; p.mu.Unlock() }
func (p *fakePlayer) Close() { p.mu.Lock(); p.playing = false; p.closed = true; p.mu.Unlock() }

func (p *fakePlayer) SetVolume(v float64) { p.mu.Lock(); p.volume = v; p.mu.Unlock() }
func (p *fakePlayer) SetSpeed(s float64)  { p.mu.Lock(); p.speed = s; p.mu.Unlock() }
func (p *fakePlayer) SetPreservesPitch(on bool) {
	p.mu.Lock()
	p.preservesPitch = on
	p.mu.Unlock()
}

func (p *fakePlayer) OnEnd(fn func()) func() {
	p.mu.Lock()
	p.onEnd = fn
	p.mu.Unlock()
	return func() {
		p.mu.Lock()
		p.onEnd = nil
		p.mu.Unlock()
	}
}

func (p *fakePlayer) finish() {
	p.mu.Lock()
	p.playing = false
	fn := p.onEnd
	p.mu.Unlock()
	if fn != nil {
		go fn()
	}
}

func waitCond(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func TestParseSayVoicesSortsChineseAndDeduplicates(t *testing.T) {
	raw := `
Albert              en_US    # Hello! My name is Albert.
Bad News            en_US    # Hello! My name is Bad News.
Meijia              zh_TW    # 你好，我叫美佳。
Sinji               zh_HK    # 你好，我叫善怡。
Tingting (中文（中国大陆）) zh_CN    # 你好，我叫婷婷。
Tingting (中文（中国大陆）) zh_CN    # 你好，我叫婷婷。
Eddy (中文（中国大陆）)     zh_CN    # 你好！我叫Eddy。
malformed_line_without_lang
`
	got := ParseSayVoices(raw)
	if len(got) != 6 {
		t.Fatalf("len(got) = %d, want 6: %+v", len(got), got)
	}
	wantIDs := []string{
		"Eddy (中文（中国大陆）)",
		"Tingting (中文（中国大陆）)",
		"Meijia",
		"Sinji",
		"Albert",
		"Bad News",
	}
	for i, want := range wantIDs {
		if got[i].ID != want {
			t.Errorf("got[%d].ID = %q (lang=%q), want %q", i, got[i].ID, got[i].Lang, want)
		}
	}
	if got[1].Lang != "zh_CN" || got[1].Sample != "你好，我叫婷婷。" {
		t.Errorf("unexpected Tingting entry: %+v", got[1])
	}
}

func TestCacheHitMissLRUEvictionAndClear(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time {
		now = now.Add(time.Second)
		return now
	}

	c, err := NewCache(dir, 25, clock)
	if err != nil {
		t.Fatalf("NewCache: %v", err)
	}
	if _, ok := c.Get("fanqie_1", "ch1", "system", "Tingting", "wav", "hello"); ok {
		t.Fatal("expected cache miss on empty cache")
	}

	// Put A (10B) and B (10B): total 20B <= 25B.
	if err := c.Put("fanqie_1", "ch1", "system", "Tingting", "wav", "para A", bytes.Repeat([]byte("a"), 10)); err != nil {
		t.Fatalf("Put A: %v", err)
	}
	if err := c.Put("fanqie_1", "ch1", "system", "Tingting", "wav", "para B", bytes.Repeat([]byte("b"), 10)); err != nil {
		t.Fatalf("Put B: %v", err)
	}

	// Touch A via equivalent normalized whitespace so B becomes LRU.
	gotA, ok := c.Get("fanqie_1", "ch1", "system", "Tingting", "wav", "  para\u3000\u3000A \n")
	if !ok || len(gotA) != 10 {
		t.Fatalf("expected hit for normalized para A, ok=%v len=%d", ok, len(gotA))
	}

	// Put C (10B): total 30B > 25B -> evicts B, keeps A and C.
	if err := c.Put("fanqie_1", "ch1", "system", "Tingting", "wav", "para C", bytes.Repeat([]byte("c"), 10)); err != nil {
		t.Fatalf("Put C: %v", err)
	}
	if _, ok := c.Get("fanqie_1", "ch1", "system", "Tingting", "wav", "para B"); ok {
		t.Fatal("expected LRU entry B to be evicted")
	}
	if _, ok := c.Get("fanqie_1", "ch1", "system", "Tingting", "wav", "para A"); !ok {
		t.Fatal("expected recently read entry A to stay cached")
	}
	if _, ok := c.Get("fanqie_1", "ch1", "system", "Tingting", "wav", "para C"); !ok {
		t.Fatal("expected newest entry C to stay cached")
	}

	st := c.Stats()
	if !st.Enabled || st.Files != 2 || st.Bytes != 20 {
		t.Fatalf("unexpected stats: %+v", st)
	}

	// Path traversal inputs stay contained inside dir.
	if err := c.Put("../../evil", "../ch", "system", "", "wav", "safe", []byte("1234")); err != nil {
		t.Fatalf("Put traversal key: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "..", "..", "evil")); err == nil {
		t.Fatal("cache escaped root directory")
	}

	// Clear deletes all entries.
	if err := c.Clear(); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	st = c.Stats()
	if st.Files != 0 || st.Bytes != 0 {
		t.Fatalf("expected empty cache after Clear, got %+v", st)
	}

	// Disabled cache (limit 0) stores nothing.
	disabled, err := NewCache(dir, 0, clock)
	if err != nil {
		t.Fatalf("NewCache(0): %v", err)
	}
	_ = disabled.Put("fanqie_1", "ch1", "system", "", "wav", "x", []byte("1234"))
	if _, ok := disabled.Get("fanqie_1", "ch1", "system", "", "wav", "x"); ok {
		t.Fatal("disabled cache should never return hits")
	}
}

func TestOpenAIProviderRequestResponseAndErrors(t *testing.T) {
	wav := makeSilentWAV(22050, 32)
	var gotAuth, gotPath string
	var gotBody map[string]string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		switch gotBody["input"] {
		case "fail-json":
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"invalid api key"}}`))
		case "too-large":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(bytes.Repeat([]byte{1}, 64))
		default:
			w.Header().Set("Content-Type", "audio/wav")
			_, _ = w.Write(wav)
		}
	}))
	defer srv.Close()

	p := NewOpenAIProvider(OpenAIConfig{
		BaseURL:  srv.URL + "/v1",
		APIKey:   "sk-test-secret",
		Model:    "tts-1-hd",
		Voice:    "nova",
		Format:   FormatWAV,
		MaxBytes: 48,
	})

	// Successful request with normalized WAV smaller than MaxBytes -> bump MaxBytes first.
	p.cfg.MaxBytes = 1024
	clip, err := p.Synthesize(context.Background(), "  你好，\u3000世界  ", "")
	if err != nil {
		t.Fatalf("Synthesize: %v", err)
	}
	if gotPath != "/v1/audio/speech" {
		t.Errorf("path = %q, want /v1/audio/speech", gotPath)
	}
	if gotAuth != "Bearer sk-test-secret" {
		t.Errorf("auth = %q, want Bearer sk-test-secret", gotAuth)
	}
	if gotBody["model"] != "tts-1-hd" || gotBody["voice"] != "nova" || gotBody["response_format"] != "wav" || gotBody["input"] != "你好， 世界" {
		t.Errorf("unexpected payload: %+v", gotBody)
	}
	if clip.Format != FormatWAV || !bytes.Equal(clip.Data, wav) {
		t.Errorf("unexpected clip: fmt=%q len=%d", clip.Format, len(clip.Data))
	}

	// HTTP error message extraction.
	_, err = p.Synthesize(context.Background(), "fail-json", "")
	if err == nil || !bytes.Contains([]byte(err.Error()), []byte("invalid api key")) {
		t.Fatalf("expected extracted error message, got %v", err)
	}

	// Bounded response size.
	p.cfg.MaxBytes = 32
	_, err = p.Synthesize(context.Background(), "too-large", "")
	if !errors.Is(err, ErrPayloadTooLarge) {
		t.Fatalf("expected ErrPayloadTooLarge, got %v", err)
	}

	// OpenAIConfig must never serialize APIKey into JSON.
	raw, _ := json.Marshal(p.cfg)
	if bytes.Contains(raw, []byte("sk-test-secret")) {
		t.Fatalf("APIKey leaked into JSON: %s", raw)
	}
}

func TestEngineFallbackPrefetchChapterDoneAndSpeedClamp(t *testing.T) {
	cache, err := NewCache(t.TempDir(), 1<<20, nil)
	if err != nil {
		t.Fatalf("NewCache: %v", err)
	}

	primary := &fakeProvider{
		id: ProviderOpenAI,
		synth: func(_ context.Context, text, _ string) (AudioClip, error) {
			return AudioClip{}, errors.New("upstream 503")
		},
	}
	fallback := &fakeProvider{id: ProviderSystem}

	var playersMu sync.Mutex
	var players []*fakePlayer

	var statesMu sync.Mutex
	var states []State
	fallbackNotices := 0
	chapterDoneCount := 0

	eng := NewEngine(EngineOptions{
		Primary:        primary,
		Fallback:       fallback,
		FallbackSystem: true,
		Voice:          "alloy",
		FallbackVoice:  "Tingting",
		Format:         FormatWAV,
		Cache:          cache,
		Speed:          5, // above the 4x limit
		NewPlayer: func(clip AudioClip) (AudioPlayer, error) {
			fp := &fakePlayer{clip: clip}
			playersMu.Lock()
			players = append(players, fp)
			playersMu.Unlock()
			return fp, nil
		},
		OnState: func(st State) {
			statesMu.Lock()
			states = append(states, st)
			if st.FallbackNotice {
				fallbackNotices++
			}
			if st.ChapterDone {
				chapterDoneCount++
			}
			statesMu.Unlock()
		},
	})
	defer func() {
		eng.Stop()
		eng.Wait()
	}()

	if got := eng.State().Speed; got != 4 {
		t.Fatalf("initial speed = %v, want %v", got, MaxSpeed)
	}
	if got := eng.SetSpeed(0.1); got != MinSpeed {
		t.Fatalf("clamped low speed = %v, want %v", got, MinSpeed)
	}
	if got := eng.SetSpeed(1.25); got != 1.25 {
		t.Fatalf("speed = %v, want 1.25", got)
	}

	ch := ChapterInput{
		SourceID:   "fanqie",
		BookID:     "b1",
		ItemID:     "ch1",
		Title:      "第一章",
		Paragraphs: []string{"第一段内容", "   ", "第二段内容"},
	}
	eng.Start(ch, 0)

	// Wait for paragraph 0 to start playing AND paragraph 2 (skipping blank para 1) to be prefetched.
	waitCond(t, 2*time.Second, "para 0 playing", func() bool {
		st := eng.State()
		return st.Playing && st.ParaIdx == 0 && !st.Loading
	})
	waitCond(t, 2*time.Second, "para 2 prefetched", func() bool {
		return fallback.calls.Load() >= 2
	})

	playersMu.Lock()
	p0 := players[0]
	playersMu.Unlock()
	p0.mu.Lock()
	if p0.speed != 1.25 || !p0.preservesPitch {
		t.Errorf("player speed=%v preservesPitch=%v, want 1.25/true", p0.speed, p0.preservesPitch)
	}
	p0.mu.Unlock()

	// Finish para 0 -> should advance directly to para 2 using the prefetched clip (no 3rd synth call).
	p0.finish()
	waitCond(t, 2*time.Second, "para 2 playing", func() bool {
		st := eng.State()
		return st.Playing && st.ParaIdx == 2 && !st.Loading
	})
	if got := fallback.calls.Load(); got != 2 {
		t.Fatalf("fallback synth calls = %d, want 2 (prefetch reused)", got)
	}

	// Finish para 2 -> ChapterDone callback fires once and engine becomes idle.
	playersMu.Lock()
	p1 := players[1]
	playersMu.Unlock()
	p1.finish()
	waitCond(t, 2*time.Second, "chapter done", func() bool {
		statesMu.Lock()
		defer statesMu.Unlock()
		return chapterDoneCount == 1 && !eng.State().Active
	})

	statesMu.Lock()
	defer statesMu.Unlock()
	if fallbackNotices != 1 {
		t.Fatalf("fallbackNotices = %d, want 1 (notified once per session)", fallbackNotices)
	}
}

func TestEngineStopCancelsInFlightSynthesis(t *testing.T) {
	started := make(chan struct{})
	canceled := make(chan struct{})

	slow := &fakeProvider{
		id: ProviderOpenAI,
		synth: func(ctx context.Context, _, _ string) (AudioClip, error) {
			close(started)
			<-ctx.Done()
			close(canceled)
			return AudioClip{}, ctx.Err()
		},
	}
	fallback := &fakeProvider{id: ProviderSystem}

	eng := NewEngine(EngineOptions{
		Primary:        slow,
		Fallback:       fallback,
		FallbackSystem: true, // MUST NOT fall back when canceled by Stop()!
		NewPlayer: func(clip AudioClip) (AudioPlayer, error) {
			return &fakePlayer{clip: clip}, nil
		},
	})

	eng.Start(ChapterInput{
		BookID:     "b1",
		ItemID:     "ch1",
		Paragraphs: []string{"慢速合成段落"},
	}, 0)

	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("synthesis never started")
	}

	eng.Stop()

	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("Stop did not cancel in-flight synthesis context")
	}
	eng.Wait()

	if fallback.calls.Load() != 0 {
		t.Fatalf("fallback ran %d times on canceled request, want 0", fallback.calls.Load())
	}
	if st := eng.State(); st.Active || st.Playing || st.Loading {
		t.Fatalf("engine not idle after Stop: %+v", st)
	}
}

func TestDefaultPlayerFactoryDecodesWAV(t *testing.T) {
	p, err := DefaultPlayerFactory(AudioClip{Data: makeSilentWAV(22050, 220), Format: FormatWAV})
	if err != nil {
		t.Fatalf("DefaultPlayerFactory(WAV): %v", err)
	}
	defer p.Close()
	p.SetPreservesPitch(true)
	p.SetVolume(0.8)
	for _, speed := range []float64{1.5, 3, 4} {
		p.SetSpeed(speed)
		if got := p.(mygoPlayer).p.Speed(); got != speed {
			t.Fatalf("WAV playback speed = %v, want %v", got, speed)
		}
	}
}
