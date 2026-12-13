package music

// The state of the connection to Spotify. Tunas only watches what plays (Fase 22i): it never plays, never
// controls, never queues.

// State is where the watcher is.
type State int

// The states.
const (
	Mati    State = iota // not connected
	Mulai                // connecting (login or the first read)
	Siap                 // connected, nothing plays
	Memutar              // a song plays
	Jeda                 // a song is paused
	Galat                // an error (Code says which)
)

func (s State) String() string {
	return [...]string{"mati", "mulai", "siap", "memutar", "jeda", "galat"}[s]
}

// Status is the snapshot for the menu and /status.
type Status struct {
	State     State
	LoggedIn  bool
	Code      string
	APICalls  int // Web API calls in the last hour
	NeedLogin bool
}

// Error codes (the log holds these, never a title).
const (
	ErrAuth      = "perlu_masuk"
	ErrNetwork   = "jaringan"
	ErrPort      = "port_dipakai"
	ErrQuota     = "kuota"
	ErrForbidden = "ditolak"
)

// Message is the one line for the owner: what happened, then what to do.
func Message(code string) string {
	switch code {
	case ErrAuth:
		return "Perlu masuk Spotify lagi. Pilih Musik, Masuk Spotify."
	case ErrNetwork:
		return "Jaringan putus. Musik disambung lagi saat jaringan kembali."
	case ErrPort:
		return "Port 8888 dipakai aplikasi lain. Tutup aplikasi itu lalu coba lagi."
	case ErrQuota:
		return "Kuota Spotify habis untuk sementara. Coba lagi nanti."
	case ErrForbidden:
		return "Spotify menolak membaca pemutar. Masuk lagi dengan akun yang benar."
	}
	return "Musik bermasalah. Coba sambungkan lagi."
}

// StatusCode maps an HTTP status of the Web API to an error code ("" = fine).
func StatusCode(status int) string {
	switch {
	case status >= 200 && status < 300:
		return ""
	case status == 401:
		return ErrAuth
	case status == 403:
		return ErrForbidden
	case status == 429:
		return ErrQuota
	}
	return ErrNetwork
}
