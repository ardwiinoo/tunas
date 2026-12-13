package music

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The DevTools probe (Fase 22g, C): the player of Spotify runs in a cross-origin iframe, so the page cannot see its
// media elements. With the debugging port (only when TUNAS_MUSIC_DEBUG=1, on 127.0.0.1, never in normal use) the
// agent asks every frame of the host what it plays. The answer is numbers and enums: no title, no address.

// wsConn is the least of a WebSocket client that DevTools needs (no extensions, text messages).
type wsConn struct {
	c net.Conn
	r *bufio.Reader
}

func wsDial(addr, path string) (*wsConn, error) {
	c, err := net.DialTimeout("tcp", addr, 3*time.Second)
	if err != nil {
		return nil, err
	}
	var key [16]byte
	_, _ = rand.Read(key[:])
	k := base64.StdEncoding.EncodeToString(key[:])
	_, err = fmt.Fprintf(c, "GET %s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n\r\n", path, addr, k)
	if err != nil {
		c.Close()
		return nil, err
	}
	r := bufio.NewReader(c)
	resp, err := http.ReadResponse(r, nil)
	if err != nil {
		c.Close()
		return nil, err
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		c.Close()
		return nil, fmt.Errorf("websocket: status %d", resp.StatusCode)
	}
	return &wsConn{c: c, r: r}, nil
}

func (w *wsConn) close() { w.c.Close() }

// send writes one masked text frame (a client must mask).
func (w *wsConn) send(p []byte) error { return writeFrame(w.c, p, true) }

func writeFrame(out io.Writer, p []byte, mask bool) error {
	var h []byte
	h = append(h, 0x81)
	m := byte(0)
	if mask {
		m = 0x80
	}
	switch n := len(p); {
	case n < 126:
		h = append(h, m|byte(n))
	case n < 1<<16:
		h = append(h, m|126, byte(n>>8), byte(n))
	default:
		h = append(h, m|127)
		h = binary.BigEndian.AppendUint64(h, uint64(n))
	}
	body := p
	if mask {
		var k [4]byte
		_, _ = rand.Read(k[:])
		h = append(h, k[:]...)
		body = make([]byte, len(p))
		for i := range p {
			body[i] = p[i] ^ k[i%4]
		}
	}
	_, err := out.Write(append(h, body...))
	return err
}

// recv reads one complete text message (fragments joined; pings and pongs skipped).
func (w *wsConn) recv() ([]byte, error) { return readMessage(w.r) }

func readMessage(r *bufio.Reader) ([]byte, error) {
	var msg []byte
	for {
		var h [2]byte
		if _, err := io.ReadFull(r, h[:]); err != nil {
			return nil, err
		}
		fin, op, masked, n := h[0]&0x80 != 0, h[0]&0x0f, h[1]&0x80 != 0, uint64(h[1]&0x7f)
		switch n {
		case 126:
			var b [2]byte
			if _, err := io.ReadFull(r, b[:]); err != nil {
				return nil, err
			}
			n = uint64(binary.BigEndian.Uint16(b[:]))
		case 127:
			var b [8]byte
			if _, err := io.ReadFull(r, b[:]); err != nil {
				return nil, err
			}
			n = binary.BigEndian.Uint64(b[:])
		}
		if n > 1<<24 {
			return nil, errors.New("websocket: frame too large")
		}
		var key [4]byte
		if masked {
			if _, err := io.ReadFull(r, key[:]); err != nil {
				return nil, err
			}
		}
		p := make([]byte, n)
		if _, err := io.ReadFull(r, p); err != nil {
			return nil, err
		}
		if masked {
			for i := range p {
				p[i] ^= key[i%4]
			}
		}
		switch op {
		case 8:
			return nil, io.EOF
		case 9, 10:
			continue
		}
		msg = append(msg, p...)
		if fin {
			return msg, nil
		}
	}
}

// cdp is one DevTools session on one target.
type cdp struct {
	ws *wsConn
	id int
}

func (c *cdp) call(method string, params map[string]any) (json.RawMessage, error) {
	c.id++
	b, _ := json.Marshal(map[string]any{"id": c.id, "method": method, "params": params})
	_ = c.ws.c.SetDeadline(time.Now().Add(4 * time.Second))
	if err := c.ws.send(b); err != nil {
		return nil, err
	}
	for {
		m, err := c.ws.recv()
		if err != nil {
			return nil, err
		}
		var resp struct {
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(m, &resp) != nil || resp.ID != c.id {
			continue // an event
		}
		if resp.Error != nil {
			return nil, errors.New(resp.Error.Message)
		}
		return resp.Result, nil
	}
}

type probeTarget struct {
	Type string `json:"type"`
	WS   string `json:"webSocketDebuggerUrl"`
}

// debugPort reads the port Edge chose (--remote-debugging-port=0) from the profile.
func debugPort(profile string) (int, error) {
	b, err := os.ReadFile(filepath.Join(profile, "DevToolsActivePort"))
	if err != nil {
		return 0, err
	}
	first, _, _ := strings.Cut(string(b), "\n")
	return strconv.Atoi(strings.TrimSpace(first))
}

// queryAll returns the instances of a class of the frame (Runtime.queryObjects) mapped by fn (a JS function body
// that returns plain data).
func (c *cdp) queryAll(class, fn string) ([]map[string]any, error) {
	r, err := c.call("Runtime.evaluate", map[string]any{"expression": "typeof " + class + " === 'undefined' ? null : " + class + ".prototype"})
	if err != nil {
		return nil, err
	}
	var ev struct {
		Result struct {
			ObjectID string `json:"objectId"`
		} `json:"result"`
	}
	_ = json.Unmarshal(r, &ev)
	if ev.Result.ObjectID == "" {
		return nil, nil
	}
	r, err = c.call("Runtime.queryObjects", map[string]any{"prototypeObjectId": ev.Result.ObjectID})
	if err != nil {
		return nil, err
	}
	var q struct {
		Objects struct {
			ObjectID string `json:"objectId"`
		} `json:"objects"`
	}
	_ = json.Unmarshal(r, &q)
	if q.Objects.ObjectID == "" {
		return nil, nil
	}
	r, err = c.call("Runtime.callFunctionOn", map[string]any{"objectId": q.Objects.ObjectID, "returnByValue": true,
		"functionDeclaration": "function(){ return this.map(function(e){ " + fn + " }); }"})
	if err != nil {
		return nil, err
	}
	var v struct {
		Result struct {
			Value []map[string]any `json:"value"`
		} `json:"result"`
	}
	_ = json.Unmarshal(r, &v)
	return v.Result.Value, nil
}

// ProbeFrames asks every page and iframe of the host what media it holds. Each line is a frame: the kind of
// frame, then numbers and enums. Nothing else leaves a frame.
func ProbeFrames(profile string) ([]string, error) {
	port, err := debugPort(profile)
	if err != nil {
		return nil, err
	}
	addr := "127.0.0.1:" + strconv.Itoa(port)
	cl := &http.Client{Timeout: 3 * time.Second}
	resp, err := cl.Get("http://" + addr + "/json/list")
	if err != nil {
		return nil, err
	}
	var targets []probeTarget
	err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&targets)
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	var lines []string
	for _, t := range targets {
		if t.Type != "page" && t.Type != "iframe" {
			continue
		}
		path := strings.TrimPrefix(t.WS, "ws://"+addr)
		ws, err := wsDial(addr, path)
		if err != nil {
			lines = append(lines, fmt.Sprintf("frame=%s probe_error=dial", t.Type))
			continue
		}
		c := &cdp{ws: ws}
		media, _ := c.queryAll("HTMLMediaElement", `return {tag: e.tagName.toLowerCase(), paused: e.paused, muted: e.muted, vol: Math.round(e.volume*100), ready: e.readyState, net: e.networkState, cur: Math.round(e.currentTime), err: e.error ? e.error.code : 0, keys: !!e.mediaKeys, src: e.src ? 1 : 0, attached: e.isConnected};`)
		eme, _ := c.queryAll("MediaKeySession", `var s = []; try { e.keyStatuses.forEach(function(v){ s.push(String(v)); }); } catch (x) {} return {statuses: s.join(","), closed: false};`)
		ctxs, _ := c.queryAll("AudioContext", `return {state: e.state};`)
		ws.close()
		lines = append(lines, frameLine(t.Type, media, eme, ctxs))
	}
	sort.Strings(lines)
	return lines, nil
}

var enumWord = func(s string) string {
	var b bytes.Buffer
	for _, r := range s {
		if r >= 'a' && r <= 'z' || r == ',' || r == '-' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// frameLine is one log line for a frame.
func frameLine(kind string, media, eme, ctxs []map[string]any) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "frame=%s media=%d eme_sessions=%d audio_contexts=%d", enumWord(kind), len(media), len(eme), len(ctxs))
	num := func(m map[string]any, k string) string {
		switch v := m[k].(type) {
		case float64:
			return strconv.FormatFloat(v, 'f', -1, 64)
		case bool:
			return strconv.FormatBool(v)
		}
		return "?"
	}
	for i, m := range media {
		if i >= 3 {
			break
		}
		fmt.Fprintf(&sb, " m%d={tag=%s paused=%s muted=%s vol=%s ready=%s net=%s cur=%s err=%s keys=%s src=%s attached=%s}", i, enumWord(fmt.Sprint(m["tag"])),
			num(m, "paused"), num(m, "muted"), num(m, "vol"), num(m, "ready"), num(m, "net"), num(m, "cur"), num(m, "err"), num(m, "keys"), num(m, "src"), num(m, "attached"))
	}
	for i, m := range eme {
		if i >= 3 {
			break
		}
		fmt.Fprintf(&sb, " eme%d=%s", i, enumWord(fmt.Sprint(m["statuses"])))
	}
	for i, m := range ctxs {
		if i >= 3 {
			break
		}
		fmt.Fprintf(&sb, " ctx%d=%s", i, enumWord(fmt.Sprint(m["state"])))
	}
	return sb.String()
}
