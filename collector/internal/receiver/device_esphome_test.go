package receiver

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"selbst-ableser/collector/internal/telegram"
)

// The telegrams are real ones (the captures behind rtl433_test.go). The log
// lines around them are not a capture: they are built from the source of
// the firmware and of ESPHome's logger, see esphomeDevice.
const (
	esphomeAllocatorHex  = "32446850087579106980a0119f333201e012be0024092d09000000000000000000050a0c111410141d1f1e1b141711110d0801"
	esphomeConverterHex  = "4b4468502643660295377216395403a85cfe07b0003005155ed42729bf7f5a37d10b621e0f72adeba4110e779226de018d7453823ebfe86d613ba2d7c223c4926f52463a598d330fc43078b5"
	esphomeAllocator2Hex = "32446850823970106980a0119f331b00e012080032091e09000000000000000000000000000000020402001106040000000000"
)

// esphomeLog is one info-level log line as ESPHome prints it.
func esphomeLog(message string) string {
	return "\x1b[0;32m[I][wmbus_usb:123]: " + message + "\x1b[0m\n"
}

// esphomeTelegram is the log line for one telegram. The clock is unset, as
// on an ESP without a network.
func esphomeTelegram(rssi int, rawHex string) string {
	return esphomeLog(fmt.Sprintf("T1;1;1;1970-01-01 00:03:12.00Z;%d;;;0x%s", rssi, strings.ToUpper(rawHex)))
}

// esphomeOrdinaryLog is what else is in the stream.
var esphomeOrdinaryLog = "ESP-ROM:esp32s3-20210327\r\n" +
	esphomeLog("wmbus alive") +
	esphomeLog("Have data (decoded=51 bytes, raw=84 bytes) [RSSI: -78dBm, mode: T1 A, mfr:TCH id:10797508 ver:105 type:128 ci:A0]") +
	"\n"

func parseESPHomeStream(t *testing.T, stream string) []Telegram {
	t.Helper()
	var tels []Telegram
	for _, line := range splitAll(t, esphomeDevice{}, []byte(stream)) {
		if tel, err := (esphomeDevice{}).ParseFrame(line); err == nil {
			tels = append(tels, tel)
		}
	}
	return tels
}

func TestESPHomeReadsTelegramsOutOfTheLog(t *testing.T) {
	before := time.Now()
	tels := parseESPHomeStream(t, esphomeOrdinaryLog+
		esphomeTelegram(-78, esphomeAllocatorHex)+
		esphomeOrdinaryLog+
		// Without colours, and with the line ending some USB ports add.
		"[I][wmbus_usb:123]: C1;1;1;2026-12-23 10:15:02.00Z;-101;;;0x"+esphomeAllocator2Hex+"\r\n")

	want := []struct {
		meterID, rawHex string
		rssi            int
	}{
		{"10797508", esphomeAllocatorHex, -78},
		{"10703982", esphomeAllocator2Hex, -101},
	}
	if len(tels) != len(want) {
		t.Fatalf("got %d telegrams, want %d", len(tels), len(want))
	}
	for i, w := range want {
		if tels[i].MeterID != w.meterID {
			t.Errorf("telegram %d: MeterID = %s, want %s", i+1, tels[i].MeterID, w.meterID)
		}
		if tels[i].RSSI != w.rssi {
			t.Errorf("telegram %d: RSSI = %d, want %d", i+1, tels[i].RSSI, w.rssi)
		}
		if got := hex.EncodeToString(tels[i].Raw); got != w.rawHex {
			t.Errorf("telegram %d: Raw = %s, want %s", i+1, got, w.rawHex)
		}
		// The ESP's own clock (1970 in the first line) must never decide
		// which day a reading belongs to.
		if tels[i].ReceivedAt.Before(before) || tels[i].ReceivedAt.After(time.Now()) {
			t.Errorf("telegram %d: ReceivedAt = %v, want this machine's current time", i+1, tels[i].ReceivedAt)
		}
	}
}

func TestESPHomeTakesTheMeterNotTheConverter(t *testing.T) {
	tels := parseESPHomeStream(t, esphomeTelegram(-60, esphomeConverterHex))
	if len(tels) != 1 {
		t.Fatalf("got %d telegrams, want 1", len(tels))
	}
	if tels[0].MeterID != "03543916" {
		t.Errorf("MeterID = %s, want 03543916 (02664326 is the radio converter)", tels[0].MeterID)
	}
}

// TestESPHomeRejectsCutTelegrams: ESPHome cuts a log line that does not fit
// its buffer, wherever that happens to be. No cut may pass as a telegram.
func TestESPHomeRejectsCutTelegrams(t *testing.T) {
	for n := 0; n < len(esphomeAllocatorHex); n++ {
		line := strings.TrimSuffix(esphomeTelegram(-78, esphomeAllocatorHex[:n]), "\n")
		if _, err := (esphomeDevice{}).ParseFrame([]byte(line)); err == nil {
			t.Errorf("a telegram cut after %d of %d hex digits was accepted", n, len(esphomeAllocatorHex))
		}
	}

	line := esphomeTelegram(-78, esphomeAllocatorHex[:60])
	if _, err := (esphomeDevice{}).ParseFrame([]byte(line)); !errors.Is(err, telegram.ErrLength) {
		t.Errorf("err = %v, want ErrLength", err)
	}
}

func TestESPHomeSkipsUnusableLines(t *testing.T) {
	whole := esphomeTelegram(-78, esphomeAllocatorHex)
	for name, line := range map[string]string{
		"log message":          esphomeLog("wmbus alive"),
		"empty line":           "",
		"start missing":        whole[len(whole)/2:],
		"garbled hex":          strings.Replace(whole, "0x3244", "0x32#4", 1),
		"meter number not BCD": strings.Replace(whole, "08757910", "0875791A", 1),
	} {
		if tel, err := (esphomeDevice{}).ParseFrame([]byte(line)); err == nil {
			t.Errorf("%s: accepted as a telegram of meter %s", name, tel.MeterID)
		}
	}
}

func TestESPHomeReportsUnmeasuredRSSIAsZero(t *testing.T) {
	for reported, want := range map[int]int{-1: -1, -125: -125, -126: 0, -127: 0, 0: 0, 1: 0} {
		tel, err := esphomeDevice{}.ParseFrame([]byte(esphomeTelegram(reported, esphomeAllocatorHex)))
		if err != nil {
			t.Fatalf("ParseFrame with RSSI %d: %v", reported, err)
		}
		if tel.RSSI != want {
			t.Errorf("reported %d: RSSI = %d, want %d", reported, tel.RSSI, want)
		}
	}
}

func TestESPHomeWaitsForTheRestOfALine(t *testing.T) {
	line := esphomeTelegram(-78, esphomeAllocatorHex)
	frame, consumed, err := esphomeDevice{}.SplitFrame([]byte(line[:40]))
	if err != telegram.ErrIncompleteFrame || frame != nil || consumed != 0 {
		t.Errorf("SplitFrame = %q, %d, %v, want everything kept until the line is complete", frame, consumed, err)
	}
}

// TestESPHomeDiscardsNoiseInsteadOfBuffering: at the wrong baud rate no
// line may ever end, and the read buffer must not grow without bound.
func TestESPHomeDiscardsNoiseInsteadOfBuffering(t *testing.T) {
	noise := make([]byte, esphomeMaxLine+1)
	_, consumed, err := esphomeDevice{}.SplitFrame(noise)
	if err != telegram.ErrIncompleteFrame {
		t.Fatalf("err = %v, want ErrIncompleteFrame", err)
	}
	if consumed != len(noise) {
		t.Errorf("consumed = %d, want all %d noise bytes discarded", consumed, len(noise))
	}
}

func TestESPHomeIsRegistered(t *testing.T) {
	dev, err := DeviceByName("esphome")
	if err != nil {
		t.Fatalf("DeviceByName: %v", err)
	}
	if dev.BaudRate() != 115200 {
		t.Errorf("baud rate = %d, want ESPHome's default 115200", dev.BaudRate())
	}
}

// TestSerialSourceReceivesFromESPHome goes through the real SerialSource,
// joining the log in the middle of a telegram and delivering it in chunks
// that cut lines in half.
func TestSerialSourceReceivesFromESPHome(t *testing.T) {
	first := esphomeTelegram(-78, esphomeAllocatorHex)
	stream := first[len(first)-30:] + esphomeOrdinaryLog +
		esphomeTelegram(-78, esphomeAllocatorHex) +
		esphomeTelegram(-60, esphomeConverterHex) + esphomeOrdinaryLog +
		esphomeTelegram(-90, esphomeAllocator2Hex)

	p := newScriptedPort()
	go func() {
		for off := 0; off < len(stream); off += 100 {
			p.reads <- []byte(stream[off:min(off+100, len(stream))])
		}
	}()

	src := NewSerialSource(func() (Port, string, error) { return p, "test-port", nil }, esphomeDevice{})
	defer src.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for i, want := range []string{"10797508", "03543916", "10703982"} {
		tel, err := src.Next(ctx)
		if err != nil {
			t.Fatalf("telegram %d: Next: %v", i+1, err)
		}
		if tel.MeterID != want {
			t.Errorf("telegram %d: MeterID = %s, want %s", i+1, tel.MeterID, want)
		}
	}
	if wrote := p.written.Load(); wrote != 0 {
		t.Errorf("%d bytes were sent to the receiver, want none", wrote)
	}
}
