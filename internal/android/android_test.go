package android

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/domain"
)

func TestParseDevices(t *testing.T) {
	out := `* daemon started successfully
List of devices attached
adb-37211FDH2000AB-xYz12a._adb-tls-connect._tcp device product:husky model:Pixel_8 device:husky transport_id:3
R58M12345      unauthorized usb:1-1 transport_id:2
192.168.1.50:41235     offline transport_id:4

`
	got := ParseDevices(out)
	if len(got) != 3 {
		t.Fatalf("got %+v", got)
	}
	if got[0].State != "device" || got[0].Model != "Pixel 8" || got[0].USB {
		t.Fatalf("wifi transport: %+v", got[0])
	}
	if got[1].State != "unauthorized" || !got[1].USB {
		t.Fatalf("usb transport: %+v", got[1])
	}
}

func TestSerialFromServiceName(t *testing.T) {
	for in, want := range map[string]string{
		"adb-37211FDH2000AB-xYz12a": "37211FDH2000AB",
		"adb-R58M1-2-abcdef":        "R58M1-2",
		"studio-abc":                "",
		"adb-":                      "",
	} {
		if got := SerialFromServiceName(in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}

const sampleInfo = `@serial
37211FDH2000AB
@model
Pixel 8
@market

@vendormarket

@release
15
@name
Pixel di Giulia
@battery
Current Battery Service state:
  AC powered: false
  USB powered: true
  Wireless powered: false
  status: 2
  level: 81
  scale: 100
@df
Filesystem       1K-blocks     Used Available Use% Mounted on
/dev/block/dm-48 115412312 64125432  51286880  56% /data
`

func TestParseInfo(t *testing.T) {
	s := ParseInfo(sampleInfo)
	if s.Serial != "37211FDH2000AB" || s.Model != "Pixel 8" || s.OSVersion != "Android 15" || s.Name != "Pixel di Giulia" {
		t.Fatalf("identity: %+v", s)
	}
	if s.Battery == nil || *s.Battery != 81 || s.Charging == nil || !*s.Charging {
		t.Fatalf("battery: %+v %+v", s.Battery, s.Charging)
	}
	if s.StorageTotal == nil || *s.StorageTotal != 115412312*1024 || *s.StorageFree != 51286880*1024 {
		t.Fatalf("storage: %v %v", s.StorageTotal, s.StorageFree)
	}
	if _, err := s.Normalize(); err == nil {
		t.Fatal("a sighting without connection must not validate")
	}
	samsung := ParseInfo(strings.Replace(sampleInfo, "@vendormarket\n", "@vendormarket\nGalaxy S23 Ultra\n", 1))
	if samsung.Model != "Galaxy S23 Ultra" {
		t.Fatalf("marketing name: %q", samsung.Model)
	}
}

type fakeADB struct {
	mu         sync.Mutex
	transports []Transport
	connects   []string
	pairs      []string
	pairSerial string
}

func (f *fakeADB) Devices(context.Context) ([]Transport, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Transport(nil), f.transports...), nil
}
func (f *fakeADB) Shell(_ context.Context, id, _ string) (string, error) {
	return strings.Replace(sampleInfo, "37211FDH2000AB", strings.SplitN(id, ":", 2)[0]+"SER", 1), nil
}
func (f *fakeADB) Connect(_ context.Context, addr string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.connects = append(f.connects, addr)
	f.transports = append(f.transports, Transport{ID: addr, State: "device"})
	return nil
}
func (f *fakeADB) Disconnect(_ context.Context, addr string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	var keep []Transport
	for _, t := range f.transports {
		if t.ID != addr {
			keep = append(keep, t)
		}
	}
	f.transports = keep
	return nil
}
func (f *fakeADB) Pair(_ context.Context, addr, code string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pairs = append(f.pairs, addr+" "+code)
	return f.pairSerial, nil
}

type fakeServices struct {
	mu sync.Mutex
	m  map[string][]Service
}

func newServices(m map[string][]Service) *fakeServices { return &fakeServices{m: m} }

func (f *fakeServices) Services(svc string) []Service {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.m[svc]
}

func (f *fakeServices) set(svc string, s []Service) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.m[svc] = s
}

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func TestDetectorConnectsOnlyPairedPhonesAndReportsToOwners(t *testing.T) {
	adb := &fakeADB{}
	services := newServices(map[string][]Service{ServiceConnect: {
		{Instance: "adb-10.0.0.5SER-aaaaaa", Addr: "10.0.0.5:4000", SeenAt: time.Now()},
		{Instance: "adb-STRANGER-bbbbbb", Addr: "10.0.0.9:4000", SeenAt: time.Now()},
	}})
	reports := map[string][]domain.Sighting{}
	d := &Detector{ADB: adb, Browser: services, Log: quiet,
		Owners: func(context.Context) (map[string][]string, error) {
			return map[string][]string{"10.0.0.5SER": {"giulia", "joji"}}, nil
		},
		Report: func(_ context.Context, u string, s []domain.Sighting) error { reports[u] = s; return nil },
	}
	if err := d.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(adb.connects) != 1 || adb.connects[0] != "10.0.0.5:4000" {
		t.Fatalf("connects: %v", adb.connects)
	}
	for _, u := range []string{"giulia", "joji"} {
		if len(reports[u]) != 1 || reports[u][0].Serial != "10.0.0.5SER" || reports[u][0].Connection != domain.ConnWiFi {
			t.Fatalf("report for %s: %+v", u, reports[u])
		}
	}
	// The phone leaves: owners get an empty report, once.
	adb.transports[0].State = "offline"
	if err := d.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(reports["giulia"]) != 0 || len(adb.transports) != 0 {
		t.Fatalf("after leaving: %+v %+v", reports["giulia"], adb.transports)
	}
}

func TestPairingByQRCode(t *testing.T) {
	adb := &fakeADB{pairSerial: "37211FDH2000AB"}
	services := newServices(map[string][]Service{})
	saved := make(chan [2]string, 1)
	p := &Pairings{ADB: adb, Browser: services, Log: quiet, TTL: 5 * time.Second,
		Save: func(_ context.Context, serial, user string) error { saved <- [2]string{serial, user}; return nil }}
	pr := p.StartQR(context.Background(), "giulia")
	if !strings.HasPrefix(pr.QR(), "WIFI:T:ADB;S:"+pr.Service+";P:"+pr.Password) {
		t.Fatalf("qr: %s", pr.QR())
	}
	// The phone scans the code and announces the pairing service.
	services.set(ServicePairing, []Service{{Instance: pr.Service, Addr: "10.0.0.5:37000", SeenAt: time.Now()}})
	select {
	case s := <-saved:
		if s != [2]string{"37211FDH2000AB", "giulia"} {
			t.Fatalf("saved %v", s)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("pairing did not complete")
	}
	time.Sleep(50 * time.Millisecond)
	got, err := p.Get("giulia", pr.ID)
	adb.mu.Lock()
	pairs := append([]string(nil), adb.pairs...)
	adb.mu.Unlock()
	if err != nil || got.Status != PairDone || pairs[0] != "10.0.0.5:37000 "+pr.Password {
		t.Fatalf("status %+v %v %v", got, err, pairs)
	}
	if _, err := p.Get("joji", pr.ID); err == nil {
		t.Fatal("another user can read the pairing")
	}
}
