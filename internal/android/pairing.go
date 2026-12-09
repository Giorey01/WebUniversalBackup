package android

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"sync"
	"time"
)

// Pairing states.
const (
	PairWaiting = "waiting" // the QR code is shown; waiting for the phone
	PairPairing = "pairing"
	PairDone    = "paired"
	PairFailed  = "failed"
)

// Pairing is one attempt to pair a phone with the server.
type Pairing struct {
	ID        string
	UserID    string
	Service   string // the name the phone announces after scanning the QR code
	Password  string
	Status    string
	Error     string // why it failed, for the user
	Serial    string
	ExpiresAt time.Time
}

// QR is the text of the QR code the phone scans in "Pair device with QR code".
func (p Pairing) QR() string { return fmt.Sprintf("WIFI:T:ADB;S:%s;P:%s;;", p.Service, p.Password) }

// Pairings pairs Android phones with the server's adb, by QR code or by code.
type Pairings struct {
	ADB     Bridge
	Browser Services
	Save    func(ctx context.Context, serial, userID string) error
	Log     *slog.Logger
	TTL     time.Duration

	mu   sync.Mutex
	list map[string]*Pairing
}

var ErrNoPairing = errors.New("no such pairing")

func randomText(n int, alphabet string) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b)
}

func (p *Pairings) ttl() time.Duration {
	if p.TTL == 0 {
		return 3 * time.Minute
	}
	return p.TTL
}

func (p *Pairings) put(pr *Pairing) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.list == nil {
		p.list = map[string]*Pairing{}
	}
	for id, old := range p.list {
		if time.Now().After(old.ExpiresAt.Add(10 * time.Minute)) {
			delete(p.list, id)
		}
	}
	p.list[pr.ID] = pr
}

func (p *Pairings) set(pr *Pairing, f func(*Pairing)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	f(pr)
}

// StartQR begins a pairing by QR code and waits for the phone in the background.
func (p *Pairings) StartQR(ctx context.Context, userID string) Pairing {
	pr := &Pairing{
		ID:        randomText(16, "abcdefghijklmnopqrstuvwxyz0123456789"),
		UserID:    userID,
		Service:   "wub-" + randomText(8, "abcdefghijklmnopqrstuvwxyz0123456789"),
		Password:  randomText(12, "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnpqrstuvwxyz23456789"),
		Status:    PairWaiting,
		ExpiresAt: time.Now().Add(p.ttl()),
	}
	p.put(pr)
	go p.waitForPhone(context.WithoutCancel(ctx), pr)
	return *pr
}

func (p *Pairings) waitForPhone(ctx context.Context, pr *Pairing) {
	ctx, cancel := context.WithDeadline(ctx, pr.ExpiresAt)
	defer cancel()
	for {
		for _, s := range p.Browser.Services(ServicePairing) {
			if s.Instance == pr.Service {
				p.pair(ctx, pr, s.Addr, pr.Password)
				return
			}
		}
		select {
		case <-ctx.Done():
			p.set(pr, func(pr *Pairing) {
				pr.Status, pr.Error = PairFailed, "Il telefono non si è fatto vedere in tempo. Il server e il telefono sono sulla stessa rete Wi-Fi?"
			})
			return
		case <-time.After(time.Second):
		}
	}
}

// WithCode pairs with the six-digit code of "Pair device with pairing code".
func (p *Pairings) WithCode(ctx context.Context, userID, host string, port int, code string) Pairing {
	pr := &Pairing{ID: randomText(16, "abcdefghijklmnopqrstuvwxyz0123456789"), UserID: userID, Status: PairPairing,
		ExpiresAt: time.Now().Add(p.ttl())}
	p.put(pr)
	p.pair(ctx, pr, net.JoinHostPort(host, strconv.Itoa(port)), code)
	p.mu.Lock()
	defer p.mu.Unlock()
	return *pr
}

func (p *Pairings) pair(ctx context.Context, pr *Pairing, addr, code string) {
	p.set(pr, func(pr *Pairing) { pr.Status = PairPairing })
	serial, err := p.ADB.Pair(ctx, addr, code)
	if err == nil && serial == "" {
		err = errors.New("adb paired but gave no serial")
	}
	if err == nil {
		err = p.Save(ctx, serial, pr.UserID)
	}
	if err != nil {
		p.Log.Info("android pairing failed", "err", err)
		p.set(pr, func(pr *Pairing) {
			pr.Status, pr.Error = PairFailed, "Abbinamento non riuscito: controlla il codice e che il debug wireless sia ancora aperto sul telefono."
		})
		return
	}
	p.set(pr, func(pr *Pairing) { pr.Status, pr.Serial = PairDone, serial })
}

// Get returns a pairing of the user.
func (p *Pairings) Get(userID, id string) (Pairing, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	pr, ok := p.list[id]
	if !ok || pr.UserID != userID {
		return Pairing{}, ErrNoPairing
	}
	return *pr, nil
}
