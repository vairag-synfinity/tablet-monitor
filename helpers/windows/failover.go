package main

// Fast failover: the active link carries video and touch; a standby link on the other path
// (USB cable <-> Wi-Fi) stays connected and answers pings, so when the active one dies we switch
// in well under a second. When the cable comes back, we move back to it automatically.

import (
	"bytes"
	"net"
	"sync"
	"time"
)

type Links struct {
	mu       sync.Mutex
	active   *Link
	standby  *Link
	onText   func(l *Link, t string)
	onSwitch func(l *Link) // called (in its own goroutine) whenever a link becomes active
}

func (m *Links) Active() *Link  { m.mu.Lock(); defer m.mu.Unlock(); return m.active }
func (m *Links) Standby() *Link { m.mu.Lock(); defer m.mu.Unlock(); return m.standby }

// Add registers a freshly connected link and starts reading from it.
func (m *Links) Add(l *Link, active bool) {
	m.mu.Lock()
	if active {
		m.active = l
	} else {
		m.standby = l
	}
	m.mu.Unlock()
	l.OnText = func(t string) {
		if m.Active() == l {
			m.onText(l, t)
		}
	}
	go func() {
		l.ReadLoop()
		m.Lost(l)
	}()
	if active {
		go m.onSwitch(l)
	}
}

func (m *Links) SendVideo(au []byte, key bool) {
	a := m.Active()
	if a == nil {
		return
	}
	if a.SendVideo(au, key) != nil {
		m.Lost(a)
	}
}

func (m *Links) Ping() {
	for _, l := range []*Link{m.Active(), m.Standby()} {
		if l != nil && l.SendText("ping") != nil {
			m.Lost(l)
		}
	}
}

// Promote makes the standby link the active one (and closes the old active link).
func (m *Links) Promote(why string) bool {
	m.mu.Lock()
	ok := m.promoteLocked(why)
	m.mu.Unlock()
	return ok
}

func (m *Links) promoteLocked(why string) bool {
	sb, old := m.standby, m.active
	if sb == nil {
		return false
	}
	m.standby = nil
	if sb.SendText("activate") != nil {
		sb.Drop()
		return false
	}
	m.active = sb
	if old != nil {
		old.Drop()
	}
	logf("%s - switched to %s", why, sb.How)
	go m.onSwitch(sb)
	return true
}

// Lost is called when a link fails; if it was the active one, the standby takes over at once.
func (m *Links) Lost(l *Link) {
	l.Drop()
	m.mu.Lock()
	defer m.mu.Unlock()
	switch l {
	case m.standby:
		m.standby = nil
		now := "nothing"
		if m.active != nil {
			now = m.active.How
		}
		logf("backup link over %s lost (still streaming over %s)", l.How, now)
	case m.active:
		m.active = nil
		what := "Wi-Fi"
		if l.USB {
			what = "USB"
		}
		if !m.promoteLocked("lost the " + what + " link") {
			logf("connection lost - reconnecting (the extra screen stays)")
		}
	}
}

// ---------------------------------------------------------------- Wi-Fi beacon

// Beacon remembers the tablet's Wi-Fi address from its UDP beacon "TABMON1 <port> <name>" (port 8444).
type Beacon struct {
	mu   sync.Mutex
	ip   string
	seen time.Time
}

func startBeacon() *Beacon {
	b := &Beacon{}
	go func() {
		pc, err := net.ListenPacket("udp4", ":8444")
		if err != nil {
			return
		}
		buf := make([]byte, 256)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				time.Sleep(time.Second)
				continue
			}
			ua, ok := addr.(*net.UDPAddr)
			if ok && bytes.HasPrefix(buf[:n], []byte("TABMON1 ")) && !ua.IP.IsLoopback() {
				b.mu.Lock()
				b.ip, b.seen = ua.IP.String(), time.Now()
				b.mu.Unlock()
			}
		}
	}()
	return b
}

// IP returns the tablet's address if a beacon arrived in the last 10 s.
func (b *Beacon) IP() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ip != "" && time.Since(b.seen) < 10*time.Second {
		return b.ip
	}
	return ""
}

func (b *Beacon) Wait(d time.Duration) string {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if ip := b.IP(); ip != "" {
			return ip
		}
	}
	return ""
}
