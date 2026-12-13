package music

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"time"
)

// Mode "app" (Fase 22h): Tunas does not play the music itself. It controls the Spotify app that is on the laptop
// (or whatever device of the account plays) through the Web API, the way the Spotify Connect remote of a phone
// does. There is no browser window, no DRM module and no audio of Tunas to go silent: the sound is the app's.
// Only the scopes of 22 are used. Nothing here is logged but names of events and numbers.

const (
	pollPlaying = 2 * time.Second
	pollIdle    = 5 * time.Second
	devEvery    = 10 * time.Second
)

// startRemote starts reading the player. It replaces the start of the browser host.
func (s *Service) startRemote() {
	s.mu.Lock()
	if s.stopRemote != nil {
		close(s.stopRemote)
	}
	stop := make(chan struct{})
	s.stopRemote = stop
	s.mu.Unlock()
	s.log.Info("music remote started")
	go s.remoteLoop(stop)
}

func (s *Service) remoteLoop(stop chan struct{}) {
	for {
		wait, again := s.remotePoll()
		if !again {
			return
		}
		select {
		case <-stop:
			return
		case <-s.nudge:
		case <-time.After(wait):
		}
	}
}

// kick asks remoteLoop to read the player now (after a command, so that the card follows at once).
func (s *Service) kick() {
	select {
	case s.nudge <- struct{}{}:
	default:
	}
}

type remotePlayer struct {
	IsPlaying  bool    `json:"is_playing"`
	ProgressMs float64 `json:"progress_ms"`
	Shuffle    bool    `json:"shuffle_state"`
	Repeat     string  `json:"repeat_state"`
	Device     struct {
		ID     string `json:"id"`
		Volume *int   `json:"volume_percent"`
	} `json:"device"`
	Item *struct {
		Name       string  `json:"name"`
		URI        string  `json:"uri"`
		DurationMs float64 `json:"duration_ms"`
		Artists    []struct {
			Name string `json:"name"`
		} `json:"artists"`
		Album struct {
			Images []struct {
				URL   string `json:"url"`
				Width int    `json:"width"`
			} `json:"images"`
		} `json:"album"`
	} `json:"item"`
}

// remotePoll reads GET /me/player once and turns it into the same events the page of the browser host sends.
// It returns how long to wait and whether to go on.
func (s *Service) remotePoll() (time.Duration, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	status, b, err := s.call(ctx, http.MethodGet, "/me/player", nil, nil)
	if err != nil {
		if isReauth(err) {
			s.setState(Galat, ErrAuth)
			s.say(Message(ErrAuth))
			return 0, false
		}
		s.setState(Galat, ErrNetwork) // maybeRetry connects again when the network is back
		return pollIdle, false
	}
	switch status {
	case http.StatusOK:
		var p remotePlayer
		if json.Unmarshal(b, &p) != nil {
			return pollIdle, true
		}
		s.fromPlayer(p)
		if p.IsPlaying {
			return pollPlaying, true
		}
		return pollIdle, true
	case http.StatusNoContent: // no device is active: the account is quiet
		s.noPlayer(ctx)
		return pollIdle, true
	case http.StatusTooManyRequests:
		return 30 * time.Second, true
	}
	if code := StatusCode(status); code == ErrAuth || code == ErrNoPremium {
		s.setState(Galat, code)
		s.say(Message(code))
		return 0, false
	}
	return 15 * time.Second, true
}

// fromPlayer reports what Spotify says plays now.
func (s *Service) fromPlayer(p remotePlayer) {
	s.mu.Lock()
	if p.Device.ID != "" {
		s.deviceID = p.Device.ID
	}
	if p.Device.Volume != nil && s.now().After(s.volHold) {
		s.vol = *p.Device.Volume
	}
	cur, id := s.state, s.deviceID
	s.mu.Unlock()
	if cur == Mulai {
		s.handleEvent(pageEvent{Name: "ready", Data: map[string]any{"device_id": id}})
	}
	rep := map[string]int{"context": 1, "track": 2}[p.Repeat]
	d := map[string]any{"paused": !p.IsPlaying, "position": p.ProgressMs, "has_track": p.Item != nil, "shuffle": p.Shuffle, "repeat_mode": float64(rep), "loading": false}
	if it := p.Item; it != nil {
		d["duration"], d["title"], d["uri"], d["cover"] = it.DurationMs, it.Name, it.URI, smallestCover(it)
		if len(it.Artists) > 0 {
			d["artist"] = it.Artists[0].Name
		}
	}
	s.handleEvent(pageEvent{Name: "state", Data: d})
}

// smallestCover is the smallest picture that is at least 64 px wide (the card shows 48 to 72); in memory only.
func smallestCover(it *struct {
	Name       string  `json:"name"`
	URI        string  `json:"uri"`
	DurationMs float64 `json:"duration_ms"`
	Artists    []struct {
		Name string `json:"name"`
	} `json:"artists"`
	Album struct {
		Images []struct {
			URL   string `json:"url"`
			Width int    `json:"width"`
		} `json:"images"`
	} `json:"album"`
}) string {
	imgs := it.Album.Images
	if len(imgs) == 0 {
		return ""
	}
	sort.SliceStable(imgs, func(i, j int) bool { return imgs[i].Width < imgs[j].Width })
	for _, i := range imgs {
		if i.Width >= 64 {
			return i.URL
		}
	}
	return imgs[len(imgs)-1].URL
}

// noPlayer is the answer 204: nothing plays. The card is ready (Siap) and the device list is read now and then, so
// that a play or an add finds the Spotify app.
func (s *Service) noPlayer(ctx context.Context) {
	s.mu.Lock()
	cur := s.state
	s.mu.Unlock()
	if cur == Mulai {
		s.handleEvent(pageEvent{Name: "ready", Data: map[string]any{"device_id": ""}})
	}
	s.handleEvent(pageEvent{Name: "state", Data: map[string]any{"has_track": false, "paused": true}})
	s.refreshDevice(ctx, false)
}

type remoteDevice struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	Active     bool   `json:"is_active"`
	Restricted bool   `json:"is_restricted"`
}

// refreshDevice reads the devices of the account and keeps the one to play on: the active one, else the
// computer, else any that takes commands. force reads even when it was read a moment ago. It reports whether
// there is one. Names are never read into a variable, so they cannot be logged.
func (s *Service) refreshDevice(ctx context.Context, force bool) bool {
	s.mu.Lock()
	if !force && s.now().Sub(s.devAt) < devEvery && s.deviceID != "" {
		s.mu.Unlock()
		return true
	}
	s.devAt = s.now()
	s.mu.Unlock()
	status, b, err := s.call(ctx, http.MethodGet, "/me/player/devices", nil, nil)
	if err != nil || status != http.StatusOK {
		return false
	}
	var r struct {
		Devices []remoteDevice `json:"devices"`
	}
	if json.Unmarshal(b, &r) != nil {
		return false
	}
	best, rank := "", 99
	for _, d := range r.Devices {
		if d.Restricted || d.ID == "" {
			continue
		}
		k := 2
		switch {
		case d.Active:
			k = 0
		case d.Type == "Computer":
			k = 1
		}
		if k < rank {
			best, rank = d.ID, k
		}
	}
	s.mu.Lock()
	s.deviceID = best
	s.mu.Unlock()
	return best != ""
}

// wakeDevice finds a device to play on. When the account has none, it starts the Spotify app (once in 30 s)
// and waits for it to show up, about ten seconds.
func (s *Service) wakeDevice(ctx context.Context) (string, bool) {
	if s.refreshDevice(ctx, true) {
		return s.deviceNow(), true
	}
	s.mu.Lock()
	start := s.now().Sub(s.launched) > 30*time.Second
	if start {
		s.launched = s.now()
	}
	s.mu.Unlock()
	if start && s.launch != nil {
		s.log.Info("music: starting the Spotify app")
		s.launch()
	}
	for i := 0; i < 12; i++ {
		select {
		case <-ctx.Done():
			return "", false
		case <-time.After(time.Second):
		}
		if s.refreshDevice(ctx, true) {
			return s.deviceNow(), true
		}
	}
	return "", false
}

func (s *Service) wakeOK(ctx context.Context) bool { _, ok := s.wakeDevice(ctx); return ok }

func (s *Service) deviceNow() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deviceID
}

// remoteSend does what the page did with a command, with the Web API, in the background.
func (s *Service) remoteSend(cmd map[string]any) bool {
	name, _ := cmd["cmd"].(string)
	s.mu.Lock()
	paused := !s.hasNP || s.np.Paused
	id := s.deviceID
	s.mu.Unlock()
	q := url.Values{}
	if id != "" {
		q.Set("device_id", id)
	}
	method, path := "", ""
	switch name {
	case "toggle":
		method, path = http.MethodPut, "/me/player/pause"
		if paused {
			path = "/me/player/play"
		}
	case "resume":
		method, path = http.MethodPut, "/me/player/play"
	case "pause":
		method, path = http.MethodPut, "/me/player/pause"
	case "next":
		method, path = http.MethodPost, "/me/player/next"
	case "prev":
		method, path = http.MethodPost, "/me/player/previous"
	case "vol":
		v, _ := cmd["value"].(float64)
		q.Set("volume_percent", fmt.Sprint(int(min(max(v, 0), 1)*100+0.5)))
		method, path = http.MethodPut, "/me/player/volume"
		s.mu.Lock()
		s.volHold = s.now().Add(3 * time.Second)
		s.mu.Unlock()
	default:
		return true // "audio", "diag", "state", ...: nothing to do without a page
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		status, _, err := s.call(ctx, method, path, q, nil)
		if err == nil && status == http.StatusNotFound && (name == "toggle" || name == "resume") { // no active device
			if id, ok := s.wakeDevice(ctx); ok {
				q.Set("device_id", id)
				_, _, _ = s.call(ctx, method, path, q, nil)
			}
		}
		s.kick()
	}()
	return true
}
