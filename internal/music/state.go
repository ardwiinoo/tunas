// Package music is the Spotify player of Tunas (PRD Fase 22): Tunas is a Spotify Connect device
// made by the Web Playback SDK in a hidden Microsoft Edge window. Only the official ways of
// Spotify are used (the SDK and the Web API, PKCE, five scopes). Nothing here records audio.
// Track titles, artists and search texts are not read, kept or logged; tokens are never logged.
package music

import "time"

// State is where the player is.
type State int

// The states of the player.
const (
	Mati        State = iota // no host window
	Mulai                    // the host is starting or connecting
	Siap                     // the device "Tunas" is ready, nothing plays
	Memutar                  // playing
	Jeda                     // paused
	Galat                    // an error (see Code)
	DiambilAlih              // another device plays on the owner's account: Tunas stopped and waits (Fase 22g, C)
)

func (s State) String() string {
	return [...]string{"mati", "mulai", "siap", "memutar", "jeda", "galat", "diambil_alih"}[s]
}

// Status is what the menu shows.
type Status struct {
	State       State
	LoggedIn    bool
	Code        string     // the error code when State is Galat
	APICalls    int        // Web API calls in the last hour
	WindowOn    bool       // the host window is on the screen (for the one click)
	NeedLogin   bool       // "Perlu masuk Spotify lagi"
	Audio       AudioState // the sound: out, silent or not known
	AudioGaveUp bool       // the repairs did not help: the card offers "Sambungkan ulang"
}

// The two ways to play: the Spotify app controlled through the Web API (default), or the SDK in a window of Edge.
const (
	ModeApp     = "app"
	ModeBrowser = "browser"
)

// Error codes (the log holds these, never a title).
const (
	ErrNoPremium   = "bukan_premium"
	ErrNoWidevine  = "widevine"
	ErrAuth        = "perlu_masuk"
	ErrConnectHang = "connect_menggantung"
	ErrNetwork     = "jaringan"
	ErrPlayback    = "gagal_memutar"
	ErrHost        = "host"
	ErrPort        = "port_dipakai"
	ErrQuota       = "kuota"
	ErrNoDevice    = "perangkat_belum_siap"
)

// Message is the one line for the owner: what happened, then what to do.
func Message(code string) string {
	switch code {
	case ErrNoPremium:
		return "Spotify menolak akunmu: perlu Premium (bukan paket seluler saja). Periksa langganan lalu coba lagi."
	case ErrNoWidevine:
		return "Peramban tidak bisa memutar musik berlisensi (Widevine tidak ada). Perbarui Microsoft Edge lalu coba lagi."
	case ErrAuth:
		return "Perlu masuk Spotify lagi. Pilih Musik, Masuk Spotify."
	case ErrConnectHang:
		return "Spotify tidak menjawab saat menyambung. Coba lagi sebentar lagi."
	case ErrNetwork:
		return "Jaringan putus. Musik disambung lagi saat jaringan kembali."
	case ErrPlayback:
		return "Lagu gagal diputar. Coba lagu lain."
	case ErrHost:
		return "Jendela pemutar tidak bisa dibuka. Pastikan Microsoft Edge terpasang."
	case ErrPort:
		return "Port 8888 dipakai aplikasi lain. Tutup aplikasi itu lalu coba lagi."
	case ErrQuota:
		return "Kuota Spotify habis untuk sementara. Coba lagi nanti."
	case ErrNoDevice:
		return "Spotify belum terbuka. Buka aplikasi Spotify di laptop lalu coba lagi."
	}
	return "Musik bermasalah. Coba sambungkan lagi."
}

// Apply is the whole state machine for what the page reports: only names and flags come in,
// never a title. It returns the new state and the error code (when Galat).
func Apply(cur State, name string, paused, hasTrack bool, message string) (State, string) {
	switch name {
	case "ready":
		if cur == Memutar || cur == Jeda || cur == DiambilAlih {
			return cur, "" // a device that is ready again does not take the music back
		}
		return Siap, ""
	case "not_ready":
		return Mulai, ""
	case "state":
		switch {
		case !hasTrack:
			if cur == Memutar || cur == Jeda {
				return Siap, ""
			}
			return cur, "" // also DiambilAlih: an empty state is no news there
		case paused:
			return Jeda, ""
		default:
			return Memutar, ""
		}
	case "account_error":
		return Galat, ErrNoPremium
	case "initialization_error":
		return Galat, ErrNoWidevine
	case "authentication_error":
		return Galat, ErrAuth
	case "playback_error":
		return Galat, ErrPlayback
	case "connect_hang":
		return Galat, ErrConnectHang
	case "sdk_load_failed", "token_fetch_failed":
		return Galat, ErrNetwork
	}
	return cur, ""
}

// closeDue says that the host should be closed: no music for the idle time.
func closeDue(st State, idleSince, now time.Time, after time.Duration) bool {
	if st == Mati || st == Memutar {
		return false
	}
	return now.Sub(idleSince) >= after
}

// The words of the takeover (Fase 22g, C).
const (
	TakenOverBubble = "Spotify diputar di perangkat lain, Tunas berhenti."
	TakenOverCard1  = "Sedang diputar di perangkat lain."
	TakenOverCard2  = "Tunas berhenti."
	ReclaimedBubble = "Memutar di Tunas; perangkat lain berhenti."
	ReclaimGap      = 5 * time.Second // the least time between two takeovers made by Tunas
)
