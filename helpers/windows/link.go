package main

// Secure WebSocket link to the Tablet Monitor app: TLS with certificate pinning,
// pairing (6-digit code shown on the tablet), keep-alive and dead-link detection.

import (
	"bufio"
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

const tabletPort = 8443

// SHA-256 of the certificate built into the Tablet Monitor app (assets/server.p12).
const tabletCertSHA256 = "3D5675ED35D2AF8E29FBC5ED071E4A29A013E5B053826F5AF5CE92A635F9DE5E"

var errPairing = errors.New("pairing failed")

type Link struct {
	W, H    int
	Host    string
	USB     bool   // over the USB cable (adb forward to 127.0.0.1)
	How     string // "USB cable" or "Wi-Fi <ip>"
	OnText  func(string)
	mu      sync.Mutex
	conn    *tls.Conn
	r       *bufio.Reader
	up      bool
	upMu    sync.RWMutex
	LastFPS int
}

func (l *Link) Connected() bool { l.upMu.RLock(); defer l.upMu.RUnlock(); return l.up }

func (l *Link) setUp(v bool) { l.upMu.Lock(); l.up = v; l.upMu.Unlock() }

func newLink(host string, w, h int) *Link {
	l := &Link{W: w, H: h, Host: host, USB: host == "127.0.0.1"}
	l.How = "Wi-Fi " + host
	if l.USB {
		l.How = "USB cable"
	}
	return l
}

// deadAfter: we ping every 0.5 s and the tablet answers at once, so silence this long means the
// link is dead. Wi-Fi gets more slack (this tablet's Wi-Fi sometimes stalls for ~0.5 s).
func (l *Link) deadAfter() time.Duration {
	if l.USB {
		return 1500 * time.Millisecond
	}
	return 3 * time.Second
}

// Connect dials the tablet, verifies it is our app, upgrades to WebSocket and pairs.
// A standby link stays idle (but answers pings) until Activate.
func (l *Link) Connect(deviceName string, standby bool) error {
	host := l.Host
	d := &net.Dialer{Timeout: 5 * time.Second}
	if standby {
		d.Timeout = 3 * time.Second
	}
	cfg := &tls.Config{InsecureSkipVerify: true} // self-signed: verified by pinning below
	conn, err := tls.DialWithDialer(d, "tcp", fmt.Sprintf("%s:%d", host, tabletPort), cfg)
	if err != nil {
		return err
	}
	certs := conn.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		conn.Close()
		return errors.New("tablet sent no certificate")
	}
	sum := sha256.Sum256(certs[0].Raw)
	if !strings.EqualFold(hex.EncodeToString(sum[:]), tabletCertSHA256) {
		conn.Close()
		return fmt.Errorf("%w: certificate mismatch, this is not your Tablet Monitor app", errPairing)
	}
	if tc, ok := conn.NetConn().(*net.TCPConn); ok {
		tc.SetNoDelay(true)
	}
	req := fmt.Sprintf("GET /ws HTTP/1.1\r\nHost: %s:%d\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n"+
		"Sec-WebSocket-Key: dGFibW9uLWhlbHBlci0xMg==\r\nSec-WebSocket-Version: 13\r\n\r\n", host, tabletPort)
	if _, err := conn.Write([]byte(req)); err != nil {
		conn.Close()
		return err
	}
	r := bufio.NewReader(conn)
	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	status, err := r.ReadString('\n')
	if err != nil || !strings.Contains(status, " 101 ") {
		conn.Close()
		return fmt.Errorf("handshake refused: %q", strings.TrimSpace(status))
	}
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			conn.Close()
			return err
		}
		if strings.TrimSpace(line) == "" {
			break
		}
	}
	l.mu.Lock()
	l.upMu.Lock()
	l.conn, l.r = conn, r
	l.upMu.Unlock()
	l.mu.Unlock()
	if err := l.pair(deviceName, standby); err != nil {
		conn.Close()
		return err
	}
	l.setUp(true)
	return nil
}

func (l *Link) pair(name string, standby bool) error {
	hello := fmt.Sprintf("hello:%s:%s", strings.ReplaceAll(name, ":", " "), cfgGet("token"))
	wait := 200 * time.Second
	if standby {
		hello += ":standby" // never triggers pairing: an unknown token is simply refused
		wait = 5 * time.Second
	}
	if err := l.send(0x1, []byte(hello)); err != nil {
		return err
	}
	for {
		l.conn.SetReadDeadline(time.Now().Add(wait))
		op, p, err := l.recv()
		if err != nil {
			return err
		}
		if op != 0x1 {
			continue
		}
		t := string(p)
		switch {
		case t == "ok":
			return nil
		case strings.HasPrefix(t, "paired:"):
			cfgSet("token", t[7:])
			logf("paired with the tablet; you won't be asked again")
			return nil
		case t == "pin?":
			if guiMode {
				fmt.Println("Type the 6-digit code shown on the tablet:")
			} else {
				fmt.Print("Type the 6-digit code shown on the tablet: ")
			}
			line := readLine()
			digits := strings.Map(func(r rune) rune {
				if r >= '0' && r <= '9' {
					return r
				}
				return -1
			}, line)
			if err := l.send(0x1, []byte("pin:"+digits)); err != nil {
				return err
			}
		case t == "denied":
			return fmt.Errorf("%w: wrong pairing code", errPairing)
		}
	}
}

// frame builds a masked client frame; an all-zero mask key leaves the payload unchanged (no CPU cost).
func frame(op byte, p []byte) []byte {
	n := len(p)
	var h []byte
	switch {
	case n < 126:
		h = []byte{0x80 | op, 0x80 | byte(n)}
	case n < 65536:
		h = []byte{0x80 | op, 0x80 | 126, byte(n >> 8), byte(n)}
	default:
		h = make([]byte, 10)
		h[0], h[1] = 0x80|op, 0x80|127
		binary.BigEndian.PutUint64(h[2:], uint64(n))
	}
	out := make([]byte, 0, len(h)+4+n)
	out = append(out, h...)
	out = append(out, 0, 0, 0, 0)
	return append(out, p...)
}

func (l *Link) send(op byte, p []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.conn == nil {
		return errors.New("not connected")
	}
	l.conn.SetWriteDeadline(time.Now().Add(l.deadAfter()))
	_, err := l.conn.Write(frame(op, p))
	return err
}

func (l *Link) recv() (byte, []byte, error) {
	for {
		var h [2]byte
		if _, err := io.ReadFull(l.r, h[:]); err != nil {
			return 0, nil, err
		}
		op, n := h[0]&0x0f, uint64(h[1]&0x7f)
		if n == 126 {
			var b [2]byte
			if _, err := io.ReadFull(l.r, b[:]); err != nil {
				return 0, nil, err
			}
			n = uint64(binary.BigEndian.Uint16(b[:]))
		} else if n == 127 {
			var b [8]byte
			if _, err := io.ReadFull(l.r, b[:]); err != nil {
				return 0, nil, err
			}
			n = binary.BigEndian.Uint64(b[:])
		}
		if n > 1<<20 {
			return 0, nil, errors.New("message too large")
		}
		p := make([]byte, n)
		if _, err := io.ReadFull(l.r, p); err != nil {
			return 0, nil, err
		}
		switch op {
		case 0x9:
			l.send(0xA, p)
			continue
		case 0x8:
			return 0, nil, errors.New("tablet closed the connection")
		}
		return op, p, nil
	}
}

// SendVideo sends one access unit: [flags][w][h][Annex B].
func (l *Link) SendVideo(au []byte, key bool) error {
	if !l.Connected() {
		return errors.New("not connected")
	}
	msg := make([]byte, 5+len(au))
	if key {
		msg[0] = 1
	}
	binary.BigEndian.PutUint16(msg[1:], uint16(l.W))
	binary.BigEndian.PutUint16(msg[3:], uint16(l.H))
	copy(msg[5:], au)
	return l.send(0x2, msg)
}

func (l *Link) SendText(t string) error { return l.send(0x1, []byte(t)) }

// Drop closes the link. It doesn't wait for a send in progress: closing a tls.Conn during a
// Write closes the socket underneath, which makes that Write fail at once.
func (l *Link) Drop() {
	l.upMu.Lock()
	l.up = false
	c := l.conn
	l.upMu.Unlock()
	if c != nil {
		c.Close()
	}
}

// ReadLoop handles tablet messages until the link drops or goes silent (see deadAfter).
func (l *Link) ReadLoop() {
	defer l.Drop()
	for {
		l.conn.SetReadDeadline(time.Now().Add(l.deadAfter()))
		op, p, err := l.recv()
		if err != nil {
			return
		}
		if op == 0x1 && l.OnText != nil {
			l.OnText(string(p))
		}
	}
}
