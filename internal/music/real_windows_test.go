//go:build windows

package music

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// beatPage plays a tone and reports, once a second, the clock of the page, the clock of the audio
// and whether the page counts as hidden. It stands in for the player page, which needs an account.
const beatPage = `<!doctype html><title>Tunas test</title><script>
const ctx = new AudioContext(); const o = ctx.createOscillator(); const g = ctx.createGain(); g.gain.value = 0.3;
o.connect(g); g.connect(ctx.destination); o.start(); ctx.resume();
let n = 0, ticks = 0, fast = 0;
setInterval(() => { fast++; }, 100);
setInterval(() => { n++; ticks = fast; fast = 0; fetch("/beat", {method: "POST", body: JSON.stringify({n, ticks, audio: ctx.currentTime, state: ctx.state, hidden: document.hidden, vis: document.visibilityState})}); }, 1000);
</script>`

type beat struct {
	N      int     `json:"n"`
	Ticks  int     `json:"ticks"` // how often a 100 ms timer ran in the last second (10 when not throttled)
	Audio  float64 `json:"audio"`
	State  string  `json:"state"`
	Hidden bool    `json:"hidden"`
	Vis    string  `json:"vis"`
}

func startBeatServer(t *testing.T) (url string, beats func() []beat) {
	return startPageServer(t, beatPage)
}

func startPageServer(t *testing.T, page string) (url string, beats func() []beat) {
	var mu sync.Mutex
	var got []beat
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(page))
	})
	mux.HandleFunc("/beat", func(w http.ResponseWriter, r *http.Request) {
		var b beat
		_ = json.NewDecoder(r.Body).Decode(&b)
		mu.Lock()
		got = append(got, b)
		mu.Unlock()
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return "http://" + ln.Addr().String() + "/", func() []beat { mu.Lock(); defer mu.Unlock(); return append([]beat(nil), got...) }
}

// testWindows are the windows of the processes the host started.
func testWindows(ws WindowSystem, root int) (out []WinInfo) {
	fam := ws.Family(uint32(root))
	for _, w := range ws.Windows() {
		if IsHostWindow(w, fam) {
			out = append(out, w)
		}
	}
	return
}

// TestRealHostIsNotInAltTabAndKeepsPlaying is the proof of defect 4 and of the audio under a hidden window.
// TUNAS_REAL_MUSIC=1 opens a real Edge window.
func TestRealHostIsNotInAltTabAndKeepsPlaying(t *testing.T) {
	if os.Getenv("TUNAS_REAL_MUSIC") == "" {
		t.Skip("set TUNAS_REAL_MUSIC=1 to open a real Edge window")
	}
	url, beats := startBeatServer(t)
	h := &edgeHost{}
	if err := h.Start(url, false); err != nil {
		t.Fatal(err)
	}
	defer h.Stop()
	ws := systemWindows()
	var seen []WinInfo
	listed := false
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) && len(beats()) < 3 {
		for _, w := range testWindows(ws, h.cmd.Process.Pid) {
			seen = append(seen, w)
			if InAltTab(w) {
				listed = true
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	if len(seen) == 0 {
		t.Fatal("the host window was never found")
	}
	last := seen[len(seen)-1]
	t.Logf("windows seen: %d; last: visible=%v ex=%#x ownerless=%v inAltTab=%v anyTimeInAltTab=%v", len(seen), last.Visible, last.Ex, last.Owner == 0, InAltTab(last), listed)
	// the page keeps running for 12 more seconds with the window hidden
	secs := 12
	if v, err := strconv.Atoi(os.Getenv("TUNAS_REAL_SECONDS")); err == nil && v > 0 {
		secs = v
	}
	time.Sleep(time.Duration(secs) * time.Second)
	bs := beats()
	slow := 0
	for _, b := range bs[2:] {
		if b.Ticks < 8 {
			slow++
		}
	}
	t.Logf("beats whose 100 ms timer was throttled: %d of %d", slow, len(bs)-2)
	if slow > 0 {
		t.Fatalf("timers were throttled in %d beats", slow)
	}
	if len(bs) < secs-4 {
		t.Fatalf("only %d heartbeats in about 15 s: the page was throttled", len(bs))
	}
	first, lastB := bs[0], bs[len(bs)-1]
	t.Logf("beats=%d first={n:%d audio:%.1f %s hidden:%v} last={n:%d audio:%.1f %s hidden:%v vis:%s}", len(bs), first.N, first.Audio, first.State, first.Hidden, lastB.N, lastB.Audio, lastB.State, lastB.Hidden, lastB.Vis)
	if lastB.State != "running" || lastB.Audio-first.Audio < float64(len(bs)-1)*0.8 {
		t.Fatalf("the audio clock stalled: %.1f s over %d beats, state %s", lastB.Audio-first.Audio, len(bs), lastB.State)
	}
	now := testWindows(ws, h.cmd.Process.Pid)
	for _, w := range now {
		if InAltTab(w) {
			t.Fatalf("the host window is in Alt+Tab: %+v", w)
		}
	}
}

// TestRealHostMemory measures the memory of the player window: by Job Object and by the old command
// line search, and with some flags added one by one (TUNAS_REAL_MUSIC=1). The real page loads the SDK
// with a made-up token, which is as far as it can go without an account.
func TestRealHostMemory(t *testing.T) {
	if os.Getenv("TUNAS_REAL_MUSIC") == "" {
		t.Skip("set TUNAS_REAL_MUSIC=1 to open a real Edge window")
	}
	variants := []struct {
		name  string
		extra []string
	}{
		{"--disable-extensions", []string{"--disable-extensions"}},
		{"ext + sync + renderer-limit=1", []string{"--disable-extensions", "--disable-sync", "--renderer-process-limit=1"}},
		{"ext + sync + renderer-limit + gpu off", []string{"--disable-extensions", "--disable-sync", "--renderer-process-limit=1", "--disable-gpu"}},
		{"ext + sync + renderer-limit + site-per-process off", []string{"--disable-extensions", "--disable-sync", "--renderer-process-limit=1", "--disable-site-isolation-trials", "--disable-features=IsolateOrigins,site-per-process"}},
		{"ext + sync + limit + in-process-gpu", []string{"--disable-extensions", "--disable-sync", "--renderer-process-limit=1", "--in-process-gpu"}},
	}
	old := Addr
	Addr = "127.0.0.1:18888" // the real agent may hold 8888
	defer func() { Addr = old }()
	for _, v := range variants {
		s, logs, _, _ := newSvc(t)
		s.mk = func() host { return &edgeHost{extra: v.extra} }
		s.auth.tok = tokens{Access: "not-a-real-token", Refresh: "R", Expires: time.Now().Add(time.Hour)}
		if err := s.serve(); err != nil {
			t.Fatal(err)
		}
		s.setState(Mulai, "")
		s.startHost(false)
		time.Sleep(14 * time.Second) // fixed point in time: the page, the CDM check and the first renderers are up
		ws, priv, n := s.HostMemoryFull(t.Context())
		s.mu.Lock()
		dir := s.host.Dir()
		s.mu.Unlock()
		oldMB, oldN := hostMemoryByCommandLine(t.Context(), dir)
		widevine := "?"
		if strings.Contains(logs.String(), "event=widevine ok=true") {
			widevine = "ok"
		} else if strings.Contains(logs.String(), "event=widevine") {
			widevine = "NOT ok"
		}
		t.Logf("%-46s job: %4d MB ws, %4d MB private, %2d processes | command line: %4d MB, %2d processes | widevine %s", v.name, ws, priv, n, oldMB, oldN, widevine)
		s.Close()
		time.Sleep(2 * time.Second)
	}
}

// TestRealHostWindows lists every top-level window of the player's processes (class, visible, tool
// window flag, in the taskbar or not; never a title) at several moments, and again after a second
// window is opened in the same profile, the way a reload or a login does (TUNAS_REAL_MUSIC=1).
func TestRealHostWindows(t *testing.T) {
	if os.Getenv("TUNAS_REAL_MUSIC") == "" {
		t.Skip("set TUNAS_REAL_MUSIC=1 to open a real Edge window")
	}
	old := Addr
	Addr = "127.0.0.1:18888"
	defer func() { Addr = old }()
	s, _, _, _ := newSvc(t)
	h := &edgeHost{}
	s.mk = func() host { return h }
	s.auth.tok = tokens{Access: "not-a-real-token", Refresh: "R", Expires: time.Now().Add(time.Hour)}
	if err := s.serve(); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.setState(Mulai, "")
	s.startHost(false)
	ws := systemWindows()
	list := func(label string) {
		in := map[uint32]bool{}
		for _, p := range h.Pids() {
			in[p] = true
		}
		var rows []string
		for _, w := range ws.Windows() {
			if !in[w.PID] {
				continue
			}
			rows = append(rows, fmt.Sprintf("%s vis=%v tool=%v app=%v owner=%v taskbar=%v", w.Class, w.Visible, w.Ex&WSExToolWindow != 0, w.Ex&WSExAppWindow != 0, w.Owner != 0, InAltTab(w)))
		}
		t.Logf("%-28s procs=%d windows=%d\n    %s", label, len(in), len(rows), strings.Join(rows, "\n    "))
	}
	list("t=0.1s")
	time.Sleep(3 * time.Second)
	list("t=3s")
	time.Sleep(27 * time.Second) // past the 20 s the quiet-down runs
	list("t=30s")
	exe, _ := findEdge()
	second := exec.Command(exe, append(edgeArgs("http://"+Addr+"/player", h.Dir(), false), "--new-window")...)
	_ = second.Start()
	for _, d := range []time.Duration{100, 300, 1000, 3000} {
		time.Sleep(d * time.Millisecond)
		list(fmt.Sprintf("second window +%dms", d))
	}
}

// TestRealAudioMatrix is the matrix of Fase 22g: a page that plays an audible tone (gain 0.3) in the
// player window, with each change of 22f on or off. For every row it reads the audio sessions of the
// processes of the window through WASAPI: the peak, the volume and the mute of the session, and the
// state of the page's AudioContext. A silent row has peak 0 (TUNAS_REAL_MUSIC=1).
func TestRealAudioMatrix(t *testing.T) {
	if os.Getenv("TUNAS_REAL_MUSIC") == "" {
		t.Skip("set TUNAS_REAL_MUSIC=1 to open a real Edge window")
	}
	rows := []struct {
		name  string
		off   map[string]bool
		extra []string
	}{
		{"22e: no memory flags, no job", map[string]bool{"memflags": true, "job": true}, nil},
		{"22f as shipped (all on)", nil, nil},
		{"memory flags off only", map[string]bool{"memflags": true}, nil},
		{"job off only", map[string]bool{"job": true}, nil},
		{"guard off only", map[string]bool{"guard": true}, nil},
		{"only --disable-extensions", map[string]bool{"memflags": true}, []string{"--disable-extensions"}},
		{"only --disable-sync", map[string]bool{"memflags": true}, []string{"--disable-sync"}},
		{"only --renderer-process-limit=1", map[string]bool{"memflags": true}, []string{"--renderer-process-limit=1"}},
	}
	audio := systemAudio()
	for _, r := range rows {
		url, beats := startBeatServer(t)
		h := &edgeHost{off: r.off, extra: r.extra}
		if err := h.Start(url, false); err != nil {
			t.Fatal(err)
		}
		time.Sleep(9 * time.Second)
		ws := systemWindows()
		var peak float32
		var minVol float32 = 2
		muted, n := false, 0
		for i := 0; i < 8; i++ {
			fam := ws.Family(uint32(h.cmd.Process.Pid))
			ss, err := audio.Read(fam)
			if err != nil {
				t.Fatal(err)
			}
			n = len(ss)
			for _, s := range ss {
				peak = max(peak, s.Peak)
				minVol = min(minVol, s.Volume)
				muted = muted || s.Muted
			}
			time.Sleep(400 * time.Millisecond)
		}
		state := "?"
		if b := beats(); len(b) > 0 {
			state = b[len(b)-1].State
		}
		t.Logf("%-36s sessions=%d peak=%.3f volume=%.2f muted=%v audioContext=%s", r.name, n, peak, minVol, muted, state)
		h.Stop()
		time.Sleep(2 * time.Second)
	}
}

// drmPage plays public Widevine test content (Shaka Player demo assets) with EME, as the Spotify page does:
// encrypted media, a Widevine license, audio out. It reports the state of the video element and any error.
const drmPage = `<!doctype html><title>Tunas drm test</title><video id="v" autoplay></video>
<script src="https://ajax.googleapis.com/ajax/libs/shaka-player/4.7.11/shaka-player.compiled.js"></script>
<script>
let err = "", st = "init"; window.onerror = (m) => { err += " onerror:" + m; };
function rep() { const v = document.getElementById("v"); fetch("/beat", {method: "POST", body: JSON.stringify({n: 1, state: st + "|" + (v ? (v.paused ? "paused" : "playing") + "|t=" + v.currentTime.toFixed(1) + "|muted=" + v.muted + "|vol=" + v.volume : "") + "|" + err})}); }
setInterval(rep, 1000);
(async () => {
  try {
    const cfg = [{initDataTypes: ["cenc"], audioCapabilities: [{contentType: 'audio/mp4; codecs="mp4a.40.2"', robustness: "SW_SECURE_CRYPTO"}]}];
    const acc = await navigator.requestMediaKeySystemAccess("com.widevine.alpha", cfg);
    await acc.createMediaKeys(); st = "eme-ok";
  } catch (e) { st = "eme-FAIL:" + (e.message || e); }
  try {
    const eme = st; st = "script:" + (typeof shaka); shaka.polyfill.installAll(); st = eme + "+poly";
    const p = new shaka.Player(document.getElementById("v")); st = eme + "+attached";
    p.configure({drm: {servers: {"com.widevine.alpha": "https://cwip-shaka-proxy.appspot.com/no_auth"}}});
    p.addEventListener("error", e => { err = "shaka " + e.detail.code; });
    await p.load("https://storage.googleapis.com/shaka-demo-assets/angel-one-widevine/dash.mpd");
    st = "loaded"; document.getElementById("v").volume = 1; await document.getElementById("v").play(); st = eme + "+play-called";
  } catch (e) { err = "ex " + (e.code || e.message || e); }
})();
</script>`

// TestRealDRMMatrix is the same matrix with encrypted (Widevine) audio. It needs the network.
func TestRealDRMMatrix(t *testing.T) {
	if os.Getenv("TUNAS_REAL_MUSIC") == "" {
		t.Skip("set TUNAS_REAL_MUSIC=1 to open a real Edge window")
	}
	rows := []struct {
		name  string
		off   map[string]bool
		extra []string
	}{
		{"22e: no memory flags, no job", map[string]bool{"memflags": true, "job": true}, nil},
		{"22f as shipped (all on)", nil, nil},
		{"memory flags off only", map[string]bool{"memflags": true}, nil},
		{"job off only", map[string]bool{"job": true}, nil},
		{"only --disable-extensions", map[string]bool{"memflags": true}, []string{"--disable-extensions"}},
		{"only --disable-sync", map[string]bool{"memflags": true}, []string{"--disable-sync"}},
		{"only --renderer-process-limit=1", map[string]bool{"memflags": true}, []string{"--renderer-process-limit=1"}},
	}
	audio := systemAudio()
	for _, r := range rows {
		url, beats := startPageServer(t, drmPage)
		h := &edgeHost{off: r.off, extra: r.extra}
		if err := h.Start(url, false); err != nil {
			t.Fatal(err)
		}
		time.Sleep(14 * time.Second)
		ws := systemWindows()
		var peak float32
		n := 0
		for i := 0; i < 8; i++ {
			ss, _ := audio.Read(ws.Family(uint32(h.cmd.Process.Pid)))
			n = len(ss)
			for _, s := range ss {
				peak = max(peak, s.Peak)
			}
			time.Sleep(400 * time.Millisecond)
		}
		state := "?"
		if b := beats(); len(b) > 0 {
			state = b[len(b)-1].State
		}
		t.Logf("%-36s sessions=%d peak=%.3f page=%s", r.name, n, peak, state)
		h.Stop()
		time.Sleep(2 * time.Second)
	}
}

// TestRealMixerOfEdge only reads (volume, mute, peak) of every audio session that belongs to an msedge
// process: the mixer of Windows keeps the volume per program, so a quiet or muted Edge entry would also
// silence the player (TUNAS_REAL_MUSIC=1).
func TestRealMixerOfEdge(t *testing.T) {
	if os.Getenv("TUNAS_REAL_MUSIC") == "" {
		t.Skip("set TUNAS_REAL_MUSIC=1")
	}
	out, err := exec.Command("powershell", "-NoProfile", "-Command", "(Get-Process msedge -ErrorAction SilentlyContinue).Id -join ','").Output()
	if err != nil {
		t.Fatal(err)
	}
	pids := map[uint32]bool{}
	for _, f := range strings.Split(strings.TrimSpace(string(out)), ",") {
		if n, err := strconv.Atoi(f); err == nil {
			pids[uint32(n)] = true
		}
	}
	ss, err := systemAudio().Read(pids)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("msedge processes %d, audio sessions %d", len(pids), len(ss))
	for _, s := range ss {
		t.Logf("session pid=%d volume=%.2f muted=%v peak=%.3f", s.PID, s.Volume, s.Muted, s.Peak)
	}
}

// TestRealProbeFrames starts the real Edge host with the debugging port on the tone page, which plays through an
// AudioContext, and checks that the probe sees it in the frame (TUNAS_REAL_MUSIC=1).
func TestRealProbeFrames(t *testing.T) {
	if os.Getenv("TUNAS_REAL_MUSIC") == "" {
		t.Skip("set TUNAS_REAL_MUSIC=1")
	}
	t.Setenv("TUNAS_MUSIC_DEBUG", "1")
	url, _ := startBeatServer(t)
	h := &edgeHost{}
	if err := h.Start(url, false); err != nil {
		t.Fatal(err)
	}
	defer h.Stop()
	time.Sleep(8 * time.Second)
	lines, perr := ProbeFrames(h.Dir())
	if perr != nil {
		time.Sleep(3 * time.Second)
		lines, perr = ProbeFrames(h.Dir())
	}
	if perr != nil {
		t.Log("probe error:", perr)
	}
	for _, l := range lines {
		t.Log(l)
	}
	found := false
	for _, l := range lines {
		found = found || strings.Contains(l, "ctx0=running")
	}
	if !found {
		t.Fatalf("the probe did not see the running AudioContext: %v", lines)
	}
}

// TestRealJobHoldsTheAudioProcess checks that the process that plays the sound (the audio service of Edge) is a
// member of the Job of the host, so that AudioWatch looks at the right sessions (TUNAS_REAL_MUSIC=1).
func TestRealJobHoldsTheAudioProcess(t *testing.T) {
	if os.Getenv("TUNAS_REAL_MUSIC") == "" {
		t.Skip("set TUNAS_REAL_MUSIC=1")
	}
	url, _ := startBeatServer(t)
	h := &edgeHost{dir: t.TempDir()}
	if err := h.Start(url, false); err != nil {
		t.Fatal(err)
	}
	defer h.Stop()
	time.Sleep(9 * time.Second)
	inJob := map[uint32]bool{}
	for _, p := range h.Pids() {
		inJob[p] = true
	}
	out, _ := exec.Command("powershell", "-NoProfile", "-Command", "(Get-Process msedge -ErrorAction SilentlyContinue).Id -join ','").Output()
	all := map[uint32]bool{}
	for _, f := range strings.Split(strings.TrimSpace(string(out)), ",") {
		if n, err := strconv.Atoi(f); err == nil {
			all[uint32(n)] = true
		}
	}
	ss, err := systemAudio().Read(all)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("job pids %d, sessions of any msedge %d", len(inJob), len(ss))
	for _, s := range ss {
		t.Logf("session pid=%d peak=%.3f inJob=%v", s.PID, s.Peak, inJob[s.PID])
	}
	mine := 0
	for _, s := range ss {
		if inJob[s.PID] && s.Peak > 0 {
			mine++
		}
	}
	if mine == 0 {
		t.Fatal("the sound comes from a process that is not in the Job: AudioWatch would call it silent")
	}
}
