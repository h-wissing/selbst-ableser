package receiver

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"time"

	"selbst-ableser/collector/internal/telegram"
)

// esphomeDevice is an ESP32 with a sub-GHz radio (SX1262, SX1276, ...)
// running the ESPHome component esphome-wmbus-bridge-rawonly
// (https://github.com/Kustonium/esphome-wmbus-bridge-rawonly), attached by
// USB.
//
// On its own that firmware only publishes over MQTT. What arrives here is
// its log output, into which one line of configuration (see
// docs/esphome.md) prints every telegram in the firmware's own rtl-wmbus
// notation:
//
//	T1;1;1;2026-12-23 10:15:02.00Z;-78;;;0x3244...
//
// So the framing is a line of text, and telegrams share the stream with
// ordinary log messages. The format was taken from the firmware's source
// (Frame::as_rtlwmbus) and that of ESPHome's logger, which puts a colour
// code and "[I][tag:line]: " in front and a colour reset behind.
//
// The firmware checks and removes the over-the-air CRC blocks and corrects
// the length byte accordingly, so the hex is a plain wM-Bus telegram.
type esphomeDevice struct{}

func (esphomeDevice) Name() string { return "esphome" }

// BaudRate is ESPHome's default for its logger. It only matters for boards
// with a USB-serial chip; the native USB port of newer ESP32s ignores it.
func (esphomeDevice) BaudRate() int { return 115200 }

// esphomeMaxLine bounds how much is buffered while waiting for the end of
// a line. The longest telegram takes some 600 characters; more than this
// without a line break is not this firmware's log at all — a different
// device, or the wrong baud rate.
const esphomeMaxLine = 4096

// esphomeTelegramPattern finds a telegram anywhere in a log line, so
// whatever the logger puts around it does not matter. The groups are the
// RSSI and the telegram itself. The fields in front of the timestamp are
// the link mode and two "checksum ok" flags the firmware always sets.
var esphomeTelegramPattern = regexp.MustCompile(`[A-Z?][0-9?];1;1;[^;]*;(-?[0-9]+);;;0x([0-9A-Fa-f]+)`)

var errNoTelegramInLine = errors.New("receiver: log line without a telegram")

// Init sends nothing: the firmware logs on its own, and does not read from
// this port.
func (esphomeDevice) Init(context.Context, Conn, func(string, []byte)) error {
	return nil
}

// SplitFrame returns the next line, without its line break. Whether it
// holds a telegram is ParseFrame's business.
func (esphomeDevice) SplitFrame(buf []byte) ([]byte, int, error) {
	end := bytes.IndexByte(buf, '\n')
	if end < 0 {
		if len(buf) > esphomeMaxLine {
			return nil, len(buf), telegram.ErrIncompleteFrame
		}
		return nil, 0, telegram.ErrIncompleteFrame
	}
	// Copied for the same reason as in innotasDevice.SplitFrame.
	return append([]byte(nil), buf[:end]...), end + 1, nil
}

// ParseFrame reads the telegram out of a log line. An ordinary log message
// is an error like any unusable frame: the caller discards it and carries
// on.
//
// The timestamp in the line is ignored in favour of this machine's clock.
// The ESP usually has no network here and therefore no idea what time it
// is, and a wrong date would file the reading under the wrong day.
func (esphomeDevice) ParseFrame(line []byte) (Telegram, error) {
	m := esphomeTelegramPattern.FindSubmatch(line)
	if m == nil {
		return Telegram{}, errNoTelegramInLine
	}
	raw, err := hex.DecodeString(string(m[2]))
	if err != nil {
		return Telegram{}, fmt.Errorf("receiver: telegram hex: %w", err)
	}
	// ESPHome silently cuts log lines that exceed its buffer, and a busy
	// USB port can lose the end of one. The rest still looks like a valid
	// telegram — ParseWMBus does not compare the length byte — and would be
	// archived as the meter's reading for the day.
	if want := int(raw[0]) + 1; len(raw) != want {
		return Telegram{}, fmt.Errorf("%w: telegram has %d bytes, expected %d", telegram.ErrLength, len(raw), want)
	}
	f, err := telegram.ParseWMBus(raw)
	if err != nil {
		return Telegram{}, err
	}
	meterID, err := f.MeterNumber() // already validated by ParseWMBus
	if err != nil {
		return Telegram{}, err
	}
	return Telegram{
		MeterID:    meterID,
		ReceivedAt: time.Now(),
		RSSI:       esphomeRSSI(string(m[1])),
		Raw:        f.Raw,
	}, nil
}

// esphomeRSSI turns the firmware's RSSI field into dBm. Values outside
// -125..-1 are its placeholders for "not measured" (the same range it
// checks before publishing one itself) and become zero, which everything
// downstream reads as "not reported".
func esphomeRSSI(field string) int {
	dBm, err := strconv.Atoi(field)
	if err != nil || dBm < -125 || dBm > -1 {
		return 0
	}
	return dBm
}
