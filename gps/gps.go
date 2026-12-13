// Copyright (c) 2026 Reiner Pröls
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in
// all copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
// SOFTWARE.
//
// SPDX-License-Identifier: MIT
//
// Author: Reiner Pröls

// GPS NMEA Parser

// sudo grep "^0:" /proc/tty/driver/ttyAMA && sleep 10 && sudo grep "^0:" /proc/tty/driver/ttyAMA
// baud=$(sudo stty -F /dev/ttyAMA0 speed); r1=$(sudo awk '/^0:/ {for(i=1;i<=NF;i++) if($i~/^rx:/) print substr($i,4)}' /proc/tty/driver/ttyAMA); sleep 10; r2=$(sudo awk '/^0:/ {for(i=1;i<=NF;i++) if($i~/^rx:/) print substr($i,4)}' /proc/tty/driver/ttyAMA); bps=$(((r2-r1)/10)); min=$((bps*13)); rec=9600; for b in 9600 19200 38400 57600 115200 230400 460800; do [ $b -ge $min ] && rec=$b && break; done; echo "Aktuell: $baud Baud | Datenrate: $bps B/s | Auslastung: $((bps*1000/baud))% | Benötigt: min. $min bps -> Empfohlen: $rec Baud"

package gps

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"io"
	"log"
	"maps"
	"math"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// https://www.nmea.org/nmea-0183.html
// https://avionicsduino.com/wp-content/uploads/2023/04/NEO-M9N_Interface_description_UBX-19035940.pdf
// https://www.ardusimple.com/nmea-protocol-and-message-description/

// NEO-M9N
// https://www.u-blox.com/sites/default/files/u-blox-M9-SPG-4.04_InterfaceDescription_UBX-21022436.pdf

const (
	KNOT_IN_MSEC               = (1852.0 / 3600.0)
	KMH_IN_MSEC                = (1.0 / 3.6)
	CLEAMUP_INTERVAL           = 5   // sec
	SATELLITE_TIMEOUT_INTERVAL = 120 // sec
)

type Trace interface {
	Print()
}

type Quality int

const (
	NotFix Quality = iota
	NormalFix
	DiffFix
	PPSFix
	RTKFix
	RTKFloat

	Estimated
	Manual
	Simul
)

func (q Quality) Rank() uint8 {
	switch q {
	case RTKFix:
		return 7
	case RTKFloat:
		return 6
	case PPSFix: // E6-PPP ("P")
		return 5
	case DiffFix: // EGNOS ("D")
		return 4
	case NormalFix: // Single ("A")
		return 3
	case Estimated:
		return 2
	case Manual, Simul:
		return 1
	default: // NotFix
		return 0
	}
}

func (q Quality) String() string {
	switch q {
	case NotFix:
		return "NotFix"
	case NormalFix:
		return "NormalFix"
	case DiffFix:
		return "DiffFix"
	case PPSFix:
		return "PPSFix"
	case RTKFix:
		return "RTKFix"
	case RTKFloat:
		return "RTKFloat"
	case Estimated:
		return "Estimated"
	case Manual:
		return "Manual"
	case Simul:
		return "Simul"
	default:
		return "???"
	}
}

type OpMode int

const (
	Manually OpMode = iota
	Automatically
)

type NavMode int

const (
	NavNoFix NavMode = iota + 1
	Nav2D
	Nav3D
)

type SignalId int

const (
	SIGNALID_UNKNOWN SignalId = iota

	GPS_L1CA // 1: L1 C/A
	GPS_L1PY // 2: L1 P(Y)
	GPS_L1M  // 3: L1 M
	GPS_L2PY // 4: L2 P(Y)
	GPS_L2CM // 5: L2C-M
	GPS_L2CL // 6: L2C-L
	GPS_L5I  // 7: L5-I
	GPS_L5Q  // 8: L5-Q

	SBAS_L1CA

	GALILEO_E5A  // 1: E5a
	GALILEO_E5B  // 2: E5b
	GALILEO_E5AB // 3: E5 a+b
	GALILEO_E6A  // 4: E6-A
	GALILEO_E6BC // 5: E6-BC
	GALILEO_L1A  // 6: L1-A
	GALILEO_L1BC // 7: L1-BC (E1)

	BEIDOU_B1I  // 1: B1I
	BEIDOU_B1Q  // 2: B1Q
	BEIDOU_B1C  // 3: B1C
	BEIDOU_B1A  // 4: B1A
	BEIDOU_B2A  // 5: B2-a
	BEIDOU_B2B  // 6: B2-b
	BEIDOU_B2AB // 7: B2 a+b
	BEIDOU_B3I  // 8: B3I
	BEIDOU_B3Q  // 9: B3Q
	BEIDOU_B3A  // A: B3A
	BEIDOU_B2I  // B: B2I
	BEIDOU_B2Q  // C: B2Q

	QZSS_L1CA // 1: L1 C/A
	QZSS_L1CD // 2: L1C (D)
	QZSS_L1CP // 3: L1C (P)
	QZSS_L1S  // 4: L1S
	QZSS_L2CM // 5: L2C-M
	QZSS_L2CL // 6: L2C-L
	QZSS_L5I  // 7: L5-I
	QZSS_L5Q  // 8: L5-Q
	QZSS_L6D  // 9: L6D
	QZSS_L6E  // A: L6E

	GLONASS_L1OF // 1: G1 C/A (L1OF)
	GLONASS_G1P  // 2: G1 P
	GLONASS_L2OF // 3: G2 C/A (L2OF)
	GLONASS_G2P  // 4: G2 P
	GLONASS_G3O  // 5: G3 (L3OC)

	NAVIC_L5SPS // 1: L5-SPS
	NAVIC_SSPS  // 2: S-SPS
	NAVIC_L5RS  // 3: L5-RS
	NAVIC_SRS   // 4: S-RS
	NAVIC_L1SPS // 5: L1-SPS
)

func (signalId SignalId) String() string {
	switch signalId {
	case SIGNALID_UNKNOWN:
		return "---"

	// GPS
	case GPS_L1CA:
		return "GPS L1 C/A"
	case GPS_L1PY:
		return "GPS L1 P(Y)"
	case GPS_L1M:
		return "GPS L1 M"
	case GPS_L2PY:
		return "GPS L2 P(Y)"
	case GPS_L2CM:
		return "GPS L2 CM"
	case GPS_L2CL:
		return "GPS L2 CL"
	case GPS_L5I:
		return "GPS L5 I"
	case GPS_L5Q:
		return "GPS L5 Q"

	// SBAS
	case SBAS_L1CA:
		return "SBAS L1 C/A"

	// Galileo
	case GALILEO_E5A:
		return "Galileo E5 a"
	case GALILEO_E5B:
		return "Galileo E5 b"
	case GALILEO_E5AB:
		return "Galileo E5 a+b"
	case GALILEO_E6A:
		return "Galileo E6 A"
	case GALILEO_E6BC:
		return "Galileo E6 BC"
	case GALILEO_L1A:
		return "Galileo L1 A"
	case GALILEO_L1BC:
		return "Galileo E1"

	// BeiDou
	case BEIDOU_B1I:
		return "BeiDou B1 I"
	case BEIDOU_B1Q:
		return "BeiDou B1 Q"
	case BEIDOU_B1C:
		return "BeiDou B1 C"
	case BEIDOU_B1A:
		return "BeiDou B1 A"
	case BEIDOU_B2A:
		return "BeiDou B2 A"
	case BEIDOU_B2B:
		return "BeiDou B2 B"
	case BEIDOU_B2AB:
		return "BeiDou B2 a+b"
	case BEIDOU_B3I:
		return "BeiDou B3 I"
	case BEIDOU_B3Q:
		return "BeiDou B3 Q"
	case BEIDOU_B3A:
		return "BeiDou B3 A"
	case BEIDOU_B2I:
		return "BeiDou B2 I"
	case BEIDOU_B2Q:
		return "BeiDou B2 Q"

	// QZSS
	case QZSS_L1CA:
		return "QZSS L1 C/A"
	case QZSS_L1CD:
		return "QZSS L1C (D)"
	case QZSS_L1CP:
		return "QZSS L1C (P)"
	case QZSS_L1S:
		return "QZSS L1 S"
	case QZSS_L2CM:
		return "QZSS L2 CM"
	case QZSS_L2CL:
		return "QZSS L2 CL"
	case QZSS_L5I:
		return "QZSS L5 I"
	case QZSS_L5Q:
		return "QZSS L5 Q"
	case QZSS_L6D:
		return "QZSS L6 D"
	case QZSS_L6E:
		return "QZSS L6 E"

	// GLONASS
	case GLONASS_L1OF:
		return "GLONASS L1 OF"
	case GLONASS_G1P:
		return "GLONASS G1 P"
	case GLONASS_L2OF:
		return "GLONASS L2 OF"
	case GLONASS_G2P:
		return "GLONASS G2 P"
	case GLONASS_G3O:
		return "GLONASS L3 OC"

	// NavIC
	case NAVIC_L5SPS:
		return "NavIC L5 SPS"
	case NAVIC_SSPS:
		return "NavIC S SPS"
	case NAVIC_L5RS:
		return "NavIC L5 RS"
	case NAVIC_SRS:
		return "NavIC S RS"
	case NAVIC_L1SPS:
		return "NavIC L1 SPS"

	default:
		return "???"
	}
}

// MarshalText: Bestimmt, wie die SignalId als JSON-Key geschrieben wird
func (signalId SignalId) MarshalText() (text []byte, err error) {
	switch signalId {
	case SIGNALID_UNKNOWN:
		return []byte("UNKNOWN"), nil

	// GPS
	case GPS_L1CA:
		return []byte("GPS_L1CA"), nil
	case GPS_L1PY:
		return []byte("GPS_L1PY"), nil
	case GPS_L1M:
		return []byte("GPS_L1M"), nil
	case GPS_L2PY:
		return []byte("GPS_L2PY"), nil
	case GPS_L2CM:
		return []byte("GPS_L2CM"), nil
	case GPS_L2CL:
		return []byte("GPS_L2CL"), nil
	case GPS_L5I:
		return []byte("GPS_L5I"), nil
	case GPS_L5Q:
		return []byte("GPS_L5Q"), nil

	// SBAS
	case SBAS_L1CA:
		return []byte("SBAS_L1CA"), nil

	// Galileo
	case GALILEO_E5A:
		return []byte("GALILEO_E5A"), nil
	case GALILEO_E5B:
		return []byte("GALILEO_E5B"), nil
	case GALILEO_E5AB:
		return []byte("GALILEO_E5AB"), nil
	case GALILEO_E6A:
		return []byte("GALILEO_E6A"), nil
	case GALILEO_E6BC:
		return []byte("GALILEO_E6BC"), nil
	case GALILEO_L1A:
		return []byte("GALILEO_L1A"), nil
	case GALILEO_L1BC:
		return []byte("GALILEO_L1BC"), nil

	// BeiDou
	case BEIDOU_B1I:
		return []byte("BEIDOU_B1I"), nil
	case BEIDOU_B1Q:
		return []byte("BEIDOU_B1Q"), nil
	case BEIDOU_B1C:
		return []byte("BEIDOU_B1C"), nil
	case BEIDOU_B1A:
		return []byte("BEIDOU_B1A"), nil
	case BEIDOU_B2A:
		return []byte("BEIDOU_B2A"), nil
	case BEIDOU_B2B:
		return []byte("BEIDOU_B2B"), nil
	case BEIDOU_B2AB:
		return []byte("BEIDOU_B2AB"), nil
	case BEIDOU_B3I:
		return []byte("BEIDOU_B3I"), nil
	case BEIDOU_B3Q:
		return []byte("BEIDOU_B3Q"), nil
	case BEIDOU_B3A:
		return []byte("BEIDOU_B3A"), nil
	case BEIDOU_B2I:
		return []byte("BEIDOU_B2I"), nil
	case BEIDOU_B2Q:
		return []byte("BEIDOU_B2Q"), nil

	// QZSS
	case QZSS_L1CA:
		return []byte("QZSS_L1CA"), nil
	case QZSS_L1CD:
		return []byte("QZSS_L1CD"), nil
	case QZSS_L1CP:
		return []byte("QZSS_L1CP"), nil
	case QZSS_L1S:
		return []byte("QZSS_L1S"), nil
	case QZSS_L2CM:
		return []byte("QZSS_L2CM"), nil
	case QZSS_L2CL:
		return []byte("QZSS_L2CL"), nil
	case QZSS_L5I:
		return []byte("QZSS_L5I"), nil
	case QZSS_L5Q:
		return []byte("QZSS_L5Q"), nil
	case QZSS_L6D:
		return []byte("QZSS_L6D"), nil
	case QZSS_L6E:
		return []byte("QZSS_L6E"), nil

	// GLONASS
	case GLONASS_L1OF:
		return []byte("GLONASS_L1OF"), nil
	case GLONASS_G1P:
		return []byte("GLONASS_G1P"), nil
	case GLONASS_L2OF:
		return []byte("GLONASS_L2OF"), nil
	case GLONASS_G2P:
		return []byte("GLONASS_G2P"), nil
	case GLONASS_G3O:
		return []byte("GLONASS_G3O"), nil

	// NavIC
	case NAVIC_L5SPS:
		return []byte("NAVIC_L5SPS"), nil
	case NAVIC_SSPS:
		return []byte("NAVIC_SSPS"), nil
	case NAVIC_L5RS:
		return []byte("NAVIC_L5RS"), nil
	case NAVIC_SRS:
		return []byte("NAVIC_SRS"), nil
	case NAVIC_L1SPS:
		return []byte("NAVIC_L1SPS"), nil

	default:
		return fmt.Appendf(nil, "SIGNALID_%d", signalId), nil
	}
}

// UnmarshalText: Erlaubt es Go, diese JSON-Keys wieder korrekt einzulesen
func (signalId *SignalId) UnmarshalText(text []byte) error {
	str := string(text)
	switch str {
	case "UNKNOWN":
		*signalId = SIGNALID_UNKNOWN

	// GPS
	case "GPS_L1CA":
		*signalId = GPS_L1CA
	case "GPS_L1PY":
		*signalId = GPS_L1PY
	case "GPS_L1M":
		*signalId = GPS_L1M
	case "GPS_L2PY":
		*signalId = GPS_L2PY
	case "GPS_L2CM":
		*signalId = GPS_L2CM
	case "GPS_L2CL":
		*signalId = GPS_L2CL
	case "GPS_L5I":
		*signalId = GPS_L5I
	case "GPS_L5Q":
		*signalId = GPS_L5Q

	// SBAS
	case "SBAS_L1CA":
		*signalId = SBAS_L1CA

	// Galileo
	case "GALILEO_E5A":
		*signalId = GALILEO_E5A
	case "GALILEO_E5B":
		*signalId = GALILEO_E5B
	case "GALILEO_E5AB":
		*signalId = GALILEO_E5AB
	case "GALILEO_E6A":
		*signalId = GALILEO_E6A
	case "GALILEO_E6BC":
		*signalId = GALILEO_E6BC
	case "GALILEO_L1A":
		*signalId = GALILEO_L1A
	case "GALILEO_L1BC":
		*signalId = GALILEO_L1BC

	// BeiDou
	case "BEIDOU_B1I":
		*signalId = BEIDOU_B1I
	case "BEIDOU_B1Q":
		*signalId = BEIDOU_B1Q
	case "BEIDOU_B1C":
		*signalId = BEIDOU_B1C
	case "BEIDOU_B1A":
		*signalId = BEIDOU_B1A
	case "BEIDOU_B2A":
		*signalId = BEIDOU_B2A
	case "BEIDOU_B2B":
		*signalId = BEIDOU_B2B
	case "BEIDOU_B2AB":
		*signalId = BEIDOU_B2AB
	case "BEIDOU_B3I":
		*signalId = BEIDOU_B3I
	case "BEIDOU_B3Q":
		*signalId = BEIDOU_B3Q
	case "BEIDOU_B3A":
		*signalId = BEIDOU_B3A
	case "BEIDOU_B2I":
		*signalId = BEIDOU_B2I
	case "BEIDOU_B2Q":
		*signalId = BEIDOU_B2Q

	// QZSS
	case "QZSS_L1CA":
		*signalId = QZSS_L1CA
	case "QZSS_L1CD":
		*signalId = QZSS_L1CD
	case "QZSS_L1CP":
		*signalId = QZSS_L1CP
	case "QZSS_L1S":
		*signalId = QZSS_L1S
	case "QZSS_L2CM":
		*signalId = QZSS_L2CM
	case "QZSS_L2CL":
		*signalId = QZSS_L2CL
	case "QZSS_L5I":
		*signalId = QZSS_L5I
	case "QZSS_L5Q":
		*signalId = QZSS_L5Q
	case "QZSS_L6D":
		*signalId = QZSS_L6D
	case "QZSS_L6E":
		*signalId = QZSS_L6E

	// GLONASS
	case "GLONASS_L1OF":
		*signalId = GLONASS_L1OF
	case "GLONASS_G1P":
		*signalId = GLONASS_G1P
	case "GLONASS_L2OF":
		*signalId = GLONASS_L2OF
	case "GLONASS_G2P":
		*signalId = GLONASS_G2P
	case "GLONASS_G3O":
		*signalId = GLONASS_G3O

	// NavIC
	case "NAVIC_L5SPS":
		*signalId = NAVIC_L5SPS
	case "NAVIC_SSPS":
		*signalId = NAVIC_SSPS
	case "NAVIC_L5RS":
		*signalId = NAVIC_L5RS
	case "NAVIC_SRS":
		*signalId = NAVIC_SRS
	case "NAVIC_L1SPS":
		*signalId = NAVIC_L1SPS

	default:
		// Versuchen, den nummerischen Fallback ("SIGNALID_X") zu parsen
		var id int
		n, err := fmt.Sscanf(str, "SIGNALID_%d", &id)
		if err != nil {
			return err
		}
		if n != 1 {
			return fmt.Errorf("unbekannter JSON-SignalId-Key: %s", str)
		}
		*signalId = SignalId(id)
	}
	return nil
}

func (n NavMode) String() string {
	switch n {
	case NavNoFix:
		return "NoFix"
	case Nav2D:
		return "Nav2D"
	case Nav3D:
		return "Nav3D"
	default:
		return "???"
	}
}

type GGA struct {
	TalkerId      string
	Time          time.Time
	Latitude      float64
	Longitude     float64
	Quality       Quality
	NumSats       int
	HDop          float32
	Altitude      float32
	AltSep        float32 // Unterschied von Meereshöe zu Ellipsoid
	DiffAge       float32 // Alter der Korrekturdaten
	DiffStationId int
}

type SatDataDetail struct {
	Id       int
	Elev     int
	Azimuth  int
	Strength float32
}

type GSV struct {
	TalkerId string
	MsgTotal int
	MsgNr    int
	NumSat   int
	Sats     []SatDataDetail
	SignalId int
}

func GetSignalId(signalId int, gpsNetwork GPSNetwork) SignalId {
	switch signalId {
	case 1: // 0x1
		switch gpsNetwork {
		case NetworkGPS:
			return GPS_L1CA
		case NetworkSBAS:
			return SBAS_L1CA
		case NetworkGalileo:
			return GALILEO_E5A
		case NetworkBeiDou:
			return BEIDOU_B1I
		case NetworkQZSS:
			return QZSS_L1CA
		case NetworkGLONASS:
			return GLONASS_L1OF
		case NetworkNaviC:
			return NAVIC_L5SPS
		}
	case 2: // 0x2
		switch gpsNetwork {
		case NetworkGPS:
			return GPS_L1PY
		case NetworkGalileo:
			return GALILEO_E5B
		case NetworkBeiDou:
			return BEIDOU_B1Q
		case NetworkQZSS:
			return QZSS_L1CD
		case NetworkGLONASS:
			return GLONASS_G1P
		case NetworkNaviC:
			return NAVIC_SSPS
		}
	case 3: // 0x3
		switch gpsNetwork {
		case NetworkGPS:
			return GPS_L1M
		case NetworkGalileo:
			return GALILEO_E5AB
		case NetworkBeiDou:
			return BEIDOU_B1C
		case NetworkQZSS:
			return QZSS_L1CP
		case NetworkGLONASS:
			return GLONASS_L2OF
		case NetworkNaviC:
			return NAVIC_L5RS
		}
	case 4: // 0x4
		switch gpsNetwork {
		case NetworkGPS:
			return GPS_L2PY
		case NetworkGalileo:
			return GALILEO_E6A
		case NetworkBeiDou:
			return BEIDOU_B1A
		case NetworkQZSS:
			return QZSS_L1S
		case NetworkGLONASS:
			return GLONASS_G2P
		case NetworkNaviC:
			return NAVIC_SRS
		}
	case 5: // 0x5
		switch gpsNetwork {
		case NetworkGPS:
			return GPS_L2CM
		case NetworkGalileo:
			return GALILEO_E6BC
		case NetworkGLONASS:
			return GLONASS_G3O
		case NetworkBeiDou:
			return BEIDOU_B2A
		case NetworkQZSS:
			return QZSS_L2CM
		case NetworkNaviC:
			return NAVIC_L1SPS
		}
	case 6: // 0x6
		switch gpsNetwork {
		case NetworkGPS:
			return GPS_L2CL
		case NetworkGalileo:
			return GALILEO_L1A
		case NetworkBeiDou:
			return BEIDOU_B2B
		case NetworkQZSS:
			return QZSS_L2CL
		}
	case 7: // 0x7
		switch gpsNetwork {
		case NetworkGPS:
			return GPS_L5I
		case NetworkGalileo:
			return GALILEO_L1BC
		case NetworkBeiDou:
			return BEIDOU_B2AB
		case NetworkQZSS:
			return QZSS_L5I
		}
	case 8: // 0x8
		switch gpsNetwork {
		case NetworkGPS:
			return GPS_L5Q
		case NetworkBeiDou:
			return BEIDOU_B3I
		case NetworkQZSS:
			return QZSS_L5Q
		}
	case 9: // 0x9
		switch gpsNetwork {
		case NetworkGPS:
			return GPS_L1CA
		case NetworkBeiDou:
			return BEIDOU_B3Q
		case NetworkQZSS:
			return QZSS_L6D
		}
	case 10: // 0xA
		switch gpsNetwork {
		case NetworkBeiDou:
			return BEIDOU_B3A
		case NetworkQZSS:
			return QZSS_L6E
		}
	case 11: // 0xB
		switch gpsNetwork {
		case NetworkBeiDou:
			return BEIDOU_B2I
		}
	case 12: // 0xC
		switch gpsNetwork {
		case NetworkBeiDou:
			return BEIDOU_B2Q
		}
	}
	return SIGNALID_UNKNOWN
}

// should not be called !!!
func getGpsNetworkFromSatId(id int) GPSNetwork {
	if id >= 1 && id <= 32 {
		return NetworkGPS
	}
	if id >= 65 && id <= 96 {
		return NetworkGLONASS
	}
	if (id >= 1 && id <= 36) || (id >= 301 && id <= 336) {
		return NetworkGalileo
	}
	if (id >= 1 && id <= 37) || (id >= 401 && id <= 437) {
		return NetworkBeiDou
	}
	if (id >= 33 && id <= 64) || (id >= 152 && id <= 158) {
		return NetworkSBAS
	}
	if id >= 173 && id <= 182 {
		return NetworkIMES
	}
	if id >= 193 && id <= 202 {
		return NetworkQZSS
	}
	if id >= 1 && id <= 14 { // wird nie erreicht
		return NetworkNaviC
	}
	return NetworkUnknown
}

/*
func getNetwork(talkerId string, satId, systemId int) GPSNetwork {
	switch talkerId {
	case "GP":
		if (satId >= 33 && satId <= 64) || (satId >= 152 && satId <= 158) {
			return NetworkSBAS
		}
		return NetworkGPS
	case "GL":
		return NetworkGLONASS
	case "GB", "BD":
		return NetworkBeiDou
	case "GA":
		return NetworkGalileo
	case "GQ":
		return NetworkQZSS
	case "GI":
		return NetworkNaviC
	default: // GN and unknown - try to identify by satID
		switch systemId {
		case 1:
			if (satId >= 33 && satId <= 64) || (satId >= 152 && satId <= 158) {
				return NetworkSBAS
			}
			return NetworkGPS
		case 2:
			return NetworkGLONASS
		case 3:
			return NetworkGalileo
		case 4:
			return NetworkBeiDou
		case 5:
			return NetworkQZSS
		case 6:
			return NetworkNaviC
		default:
			return getGpsNetworkFromSatId(satId)
		}
	}
}
*/

func getNetwork(talkerId string, satId, systemId int) GPSNetwork {
	switch talkerId {
	case "GP":
		if (satId >= 33 && satId <= 64) || (satId >= 152 && satId <= 158) {
			return NetworkSBAS
		}
		return NetworkGPS
	case "GL":
		if satId >= 33 && satId <= 64 { // SDCM
			return NetworkSBAS
		}
		return NetworkGLONASS
	case "GB", "BD":
		if satId >= 65 && satId <= 75 { // BDSBAS
			return NetworkSBAS
		}
		return NetworkBeiDou
	case "GA":
		if satId >= 37 && satId <= 64 { // EGNOS
			return NetworkSBAS
		}
		return NetworkGalileo
	case "GQ":
		if satId >= 55 && satId <= 63 { // QZSS-SAIF
			return NetworkSBAS
		}
		return NetworkQZSS
	case "GI":
		if satId >= 33 && satId <= 64 { // GAGAN
			return NetworkSBAS
		}
		return NetworkNaviC
	default: // GN and unknown - try to identify by satID
		switch systemId {
		case 1:
			if (satId >= 33 && satId <= 64) || (satId >= 152 && satId <= 158) {
				return NetworkSBAS
			}
			return NetworkGPS
		case 2:
			if satId >= 33 && satId <= 64 { // SDCM
				return NetworkSBAS
			}
			return NetworkGLONASS
		case 3:
			if satId >= 37 && satId <= 64 { // EGNOS
				return NetworkSBAS
			}
			return NetworkGalileo
		case 4:
			if satId >= 65 && satId <= 75 { // BDSBAS
				return NetworkSBAS
			}
			return NetworkBeiDou
		case 5:
			if satId >= 55 && satId <= 63 { // QZSS-SAIF
				return NetworkSBAS
			}
			return NetworkQZSS
		case 6:
			if satId >= 33 && satId <= 64 { // GAGAN
				return NetworkSBAS
			}
			return NetworkNaviC
		default:
			return getGpsNetworkFromSatId(satId)
		}
	}
}

func (gsv *GSV) getNetwork(sat *SatDataDetail) GPSNetwork {
	return getNetwork(gsv.TalkerId, sat.Id, -1)
}

type RMC struct {
	TalkerId   string
	DateTime   time.Time
	Latitude   float64
	Longitude  float64
	Valid      bool
	Speed      float32
	CourseTrue float32
	MagVar     float32
	Quality    Quality
}

type VTG struct {
	TalkerId   string
	CourseTrue float32
	CourseMag  float32
	Speed      float32
	Quality    Quality
}

type GLL struct {
	TalkerId  string
	Time      time.Time
	Latitude  float64
	Longitude float64
	Valid     bool
	Quality   Quality
}

type SatData struct {
	Id int
}

type GSA struct {
	TalkerId      string
	OperatingMode OpMode
	NavMode       NavMode
	SatDatas      []SatData
	Pdop          float32
	Vdop          float32
	Hdop          float32
	SystemId      int
}

func (gsa *GSA) getNetwork(sat *SatData) GPSNetwork {
	return getNetwork(gsa.TalkerId, sat.Id, gsa.SystemId)
}

type MsgType int

const (
	MsgError MsgType = iota
	MsgWarning
	MsgNotice
	MsgUser = 7
)

type TXT struct {
	TalkerId string
	MsgTotal int
	MsgNr    int
	MsgType  MsgType
	Txt      string
}

type GST struct {
	TalkerId     string
	Time         time.Time
	Rms          float32 // Rms von Satelitten
	StdMajor     float32 // Fehlerellipse - grosse Achse 95% Vertrauenintervall
	StdMinor     float32 // Fehlerellipse - kleine Achse 95% Vertrauenintervall
	Orientation  float32 // Fehlerellipse - Orientierung
	StdLatitude  float32 // 68% Vertrauenintervall
	StdLongitude float32 // 68% Vertrauenintervall
	StdAltitude  float32 // 68% Vertrauenintervall
}

func (g *GGA) Print() {
	log.Printf("GGA")
	log.Printf("  ID            : %s", g.TalkerId)
	log.Printf("  Time          : %v", g.Time)
	log.Printf("  Long          : %.5f", g.Longitude)
	log.Printf("  Lat           : %.5f", g.Latitude)
	log.Printf("  Alt           : %.2f", g.Altitude)
	log.Printf("  Quality       : %d", g.Quality)
	log.Printf("  NumSats       : %d", g.NumSats)
	log.Printf("  HDop          : %.2f", g.HDop)
	log.Printf("  DiffStationId : %d", g.DiffStationId)
	log.Printf("  Maps          : %s", GetGoogleMapsLink(g.Latitude, g.Longitude))
	log.Printf("  Earth         : %s", GetGoogleEarthLink(g.Latitude, g.Longitude))
}

func (r *RMC) Print() {
	log.Printf("RMC")
	log.Printf("  ID          : %s", r.TalkerId)
	log.Printf("  Valid       : %v", r.Valid)
	log.Printf("  Date / Time : %v", r.DateTime)
	log.Printf("  Long        : %.5f", r.Longitude)
	log.Printf("  Lat         : %.5f", r.Latitude)
	log.Printf("  Speed       : %.3f", r.Speed)
	log.Printf("  CourseTru   : %.3f", r.CourseTrue)
	log.Printf("  Quality     : %d", r.Quality)
	log.Printf("  MagVar      : %.3f", r.MagVar)
}

func (l *GLL) Print() {
	log.Printf("GLL")
	log.Printf("  ID          : %s", l.TalkerId)
	log.Printf("  Valid       : %v", l.Valid)
	log.Printf("  Time        : %v", l.Time)
	log.Printf("  Long        : %.5f", l.Longitude)
	log.Printf("  Lat         : %.5f", l.Latitude)
	log.Printf("  Quality     : %d", l.Quality)
}

func (v *VTG) Print() {
	log.Printf("VTG")
	log.Printf("  ID          : %s", v.TalkerId)
	log.Printf("  CourseTru   : %.3f", v.CourseTrue)
	log.Printf("  CourseMag   : %.3f", v.CourseTrue)
	log.Printf("  Speed       : %.3f", v.Speed)
	log.Printf("  Quality     : %d", v.Quality)
}

func (t *TXT) Print() {
	log.Printf("TXT")
	log.Printf("  ID          : %s", t.TalkerId)
	log.Printf("  TotalMsgs   : %d", t.MsgTotal)
	log.Printf("  MsgNr       : %d", t.MsgNr)
	log.Printf("  Type        : %d", t.MsgType)
	log.Printf("  Text        : %s", t.Txt)
}

func (g *GSA) Print() {
	s := ""
	for _, item := range g.SatDatas {
		if s != "" {
			s += ", "
		}
		s += strconv.Itoa(item.Id)
	}
	log.Printf("GSA")
	log.Printf("  ID          : %s", g.TalkerId)
	log.Printf("  OpMode      : %d", g.OperatingMode)
	log.Printf("  NavMode     : %v", g.NavMode)
	log.Printf("  SystemId    : %d", g.SystemId)
	log.Printf("  HDOP        : %.2f", g.Hdop)
	log.Printf("  VDOP        : %.2f", g.Vdop)
	log.Printf("  PDOP        : %.2f", g.Pdop)
	log.Printf("  Satellites  : %s", s)
}

func (g *GSV) Print() {
	log.Printf("GSV")
	log.Printf("  ID          : %s", g.TalkerId)
	log.Printf("  TotalMsgs   : %d", g.MsgTotal)
	log.Printf("  MsgNr       : %d", g.MsgNr)
	log.Printf("  NumSat      : %d", g.NumSat)
	for _, item := range g.Sats {
		log.Printf("    ID       : %d", item.Id)
		log.Printf("    Elev     : %d", item.Elev)
		log.Printf("    Azim     : %d", item.Azimuth)
		log.Printf("    Strength : %.3f", item.Strength)
	}

	log.Printf("  SignalID    : %d", g.SignalId)
}

func (g *GST) Print() {
	log.Printf("GST")
	log.Printf("  ID           : %s", g.TalkerId)
	log.Printf("  Time         : %v", g.Time)
	log.Printf("  Rms          : %.3f", g.Rms)
	log.Printf("  StdMajor     : %.3f", g.StdMajor)
	log.Printf("  StdMinor     : %.3f", g.StdMinor)
	log.Printf("  Orientation  : %.3f", g.Orientation)
	log.Printf("  StdLatitude  : %.3f", g.StdLatitude)
	log.Printf("  StdLongitude : %.3f", g.StdLongitude)
	log.Printf("  StdAltitude  : %.3f", g.StdAltitude)
}

type GPSNetwork int

const (
	NetworkUnknown GPSNetwork = iota
	NetworkGPS
	NetworkGLONASS
	NetworkBeiDou
	NetworkGalileo
	NetworkQZSS
	NetworkNaviC
	NetworkSBAS
	NetworkIMES
)

func (n GPSNetwork) String() string {
	switch n {
	case NetworkUnknown:
		return "Unknown"
	case NetworkGPS:
		return "GPS"
	case NetworkGLONASS:
		return "GLONASS"
	case NetworkGalileo:
		return "Galileo"
	case NetworkBeiDou:
		return "BeiDou"
	case NetworkQZSS:
		return "QZSS"
	case NetworkNaviC:
		return "NaviC"
	case NetworkSBAS:
		return "SBAS"
	case NetworkIMES:
		return "IMES"
	default:
		return "???"
	}
}

type satKey struct {
	network GPSNetwork
	id      int
}

type StrengthValue struct {
	Val float32
}

func (s StrengthValue) MarshalJSON() (text []byte, err error) {
	if math.IsNaN(float64(s.Val)) {
		return []byte("null"), nil
	} else {
		// Call marshaller for f
		return json.Marshal(s.Val)
	}
}

func (s *StrengthValue) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		s.Val = float32(math.NaN())
		return nil
	}

	var f float32
	err := json.Unmarshal(data, &f)
	if err != nil {
		return err
	}
	s.Val = f
	return nil
}

type SatInfo struct {
	Network        GPSNetwork                 `json:"nw"`
	Id             int                        `json:"id"`
	Elev           int                        `json:"el"`
	Azimuth        int                        `json:"az"`
	Strength       map[SignalId]StrengthValue `json:"st"` // SignalID as Key
	Used           bool                       `json:"us"`
	LastUpdate     time.Time                  `json:"-"`
	LastUsedUpdate time.Time                  `json:"-"`
}

func (s *SatInfo) Print() {
	log.Printf("Sat:")
	log.Printf("  Id        : %d", s.Id)
	log.Printf("  Network   : %s", s.Network.String())
	log.Printf("  Elevation : %d", s.Elev)
	log.Printf("  Azimuth   : %d", s.Azimuth)
	log.Printf("  Used      : %v", s.Used)
	log.Printf("  Strength  :")
	for key, val := range s.Strength {
		log.Printf("    %-15s  : %.2f", key.String(), val.Val)
	}
}

type GpsData struct {
	Time          atomic.Value  // time.Time
	Latitude      atomic.Uint64 // float64
	Longitude     atomic.Uint64 // float64
	Altitude      atomic.Uint32 // float32
	LastLatitude  atomic.Uint64 // float64
	LastLongitude atomic.Uint64 // float64
	LastAltitude  atomic.Uint32 // float32
	LastTime      atomic.Value  // time.Time
	Speed         atomic.Uint32 // float32
	CourseTrue    atomic.Uint32 // float32
	MagVar        atomic.Uint32 // float32
	Quality       atomic.Uint32 // Quality
	QualityRMC    atomic.Uint32 // Quality
	QualityVTG    atomic.Uint32 // Quality
	QualityGGA    atomic.Uint32 // Quality
	QualityGLL    atomic.Uint32 // Quality
	NavMode       atomic.Uint32 // NavMode
	NumSats       atomic.Uint32 // int
	HDop          atomic.Uint32 // float32
	VDop          atomic.Uint32 // float32
	PDop          atomic.Uint32 // float32
	AltSep        atomic.Uint32 // float32 // Unterschied von Meereshöe zu Ellipsoid
	Rms           atomic.Uint32 // float32 // Rms von Satelitten
	StdMajor      atomic.Uint32 // float32 // Fehlerellipse - grosse Achse
	StdMinor      atomic.Uint32 // float32 // Fehlerellipse - kleine Achse
	Orientation   atomic.Uint32 // float32 // Fehlerellipse - Orientierung
	StdLatitude   atomic.Uint32 // float32
	StdLongitude  atomic.Uint32 // float32
	StdAltitude   atomic.Uint32 // float32
	DiffAge       atomic.Uint32 // float32 // Alter der Korrekturdaten
	DiffStationId atomic.Uint32 // int
	Messages      atomic.Value  // []string
	IsReady       atomic.Bool   // bool
	Errors        atomic.Uint32 // uint32
	Sentences     atomic.Uint64 // uint64
}

func (gps *GpsData) Print() {
	log.Printf("GPSDATA:")
	t, _ := gps.Time.Load().(time.Time)
	log.Printf("  DateTime      : %v", t)
	log.Printf("  Latitude      : %.7f °", math.Float64frombits(gps.Latitude.Load()))
	log.Printf("  Longitude     : %.7f °", math.Float64frombits(gps.Longitude.Load()))
	log.Printf("  Altitude      : %.1f m", math.Float32frombits(gps.Altitude.Load()))
	log.Printf("  Speed         : %.1f m/s", math.Float32frombits(gps.Speed.Load()))
	log.Printf("  CourseTrue    : %.2f °", math.Float32frombits(gps.CourseTrue.Load()))
	log.Printf("  MagVar        : %.2f °", math.Float32frombits(gps.MagVar.Load()))
	log.Printf("  Quality       : %s", Quality(gps.Quality.Load()).String())
	log.Printf("  NavMode       : %s", NavMode(gps.NavMode.Load()).String())
	log.Printf("  NumSats       : %d", gps.NumSats.Load())
	log.Printf("  HDop          : %.1f", math.Float32frombits(gps.HDop.Load()))
	log.Printf("  VDop          : %.1f", math.Float32frombits(gps.VDop.Load()))
	log.Printf("  PDop          : %.1f", math.Float32frombits(gps.PDop.Load()))
	log.Printf("  AltSep        : %.1f m", math.Float32frombits(gps.AltSep.Load()))
	log.Printf("  Rms           : %.1f m", math.Float32frombits(gps.Rms.Load()))
	log.Printf("  StdMajor      : %.1f m", math.Float32frombits(gps.StdMajor.Load()))
	log.Printf("  StdMinor      : %.1f m", math.Float32frombits(gps.StdMinor.Load()))
	log.Printf("  Orientation   : %.1f °", math.Float32frombits(gps.Orientation.Load()))
	log.Printf("  StdLatitude   : %.1f m", math.Float32frombits(gps.StdLatitude.Load()))
	log.Printf("  StdLongitude  : %.1f m", math.Float32frombits(gps.StdLongitude.Load()))
	log.Printf("  StdAltitude   : %.1f m", math.Float32frombits(gps.StdAltitude.Load()))
	log.Printf("  DiffAge       : %.1f s", math.Float32frombits(gps.DiffAge.Load()))
	log.Printf("  DiffStationId : %d", gps.DiffStationId.Load())
	log.Printf("  Sentences : %d", gps.Sentences.Load())
	log.Printf("  Messages:")
	m, _ := gps.Messages.Load().([]string)
	for _, item := range m {
		log.Printf("    - %s", item)
	}
}

func (gps *GpsData) init() {
	gps.Time.Store(time.Time{})
	gps.LastTime.Store(time.Time{})
	gps.Latitude.Store(math.Float64bits(math.NaN()))
	gps.Longitude.Store(math.Float64bits(math.NaN()))
	gps.Altitude.Store(math.Float32bits(float32(math.NaN())))
	gps.LastLatitude.Store(math.Float64bits(math.NaN()))
	gps.LastLongitude.Store(math.Float64bits(math.NaN()))
	gps.LastAltitude.Store(math.Float32bits(float32(math.NaN())))
	gps.Speed.Store(math.Float32bits(float32(math.NaN())))
	gps.CourseTrue.Store(math.Float32bits(float32(math.NaN())))
	gps.MagVar.Store(math.Float32bits(float32(math.NaN())))
	gps.Quality.Store(^uint32(0))
	gps.NavMode.Store(^uint32(0))
	gps.NumSats.Store(^uint32(0))
	gps.HDop.Store(math.Float32bits(float32(math.NaN())))
	gps.VDop.Store(math.Float32bits(float32(math.NaN())))
	gps.PDop.Store(math.Float32bits(float32(math.NaN())))
	gps.AltSep.Store(math.Float32bits(float32(math.NaN())))
	gps.Rms.Store(math.Float32bits(float32(math.NaN())))
	gps.StdMajor.Store(math.Float32bits(float32(math.NaN())))
	gps.StdMinor.Store(math.Float32bits(float32(math.NaN())))
	gps.Orientation.Store(math.Float32bits(float32(math.NaN())))
	gps.StdLatitude.Store(math.Float32bits(float32(math.NaN())))
	gps.StdLongitude.Store(math.Float32bits(float32(math.NaN())))
	gps.StdAltitude.Store(math.Float32bits(float32(math.NaN())))
	gps.DiffAge.Store(math.Float32bits(float32(math.NaN())))
	gps.DiffStationId.Store(^uint32(0))
	gps.Errors.Store(0)
}

type Gps struct {
	Messages      []any
	reader        io.Reader
	writer        io.Writer
	flushCallBack func()
	notify        chan<- any

	satMap      map[satKey]SatInfo
	satInfoLock sync.RWMutex

	GpsSumData GpsData
	Trace      bool

	// UBX
	ubxVersion *UBXVer

	// Quectel
	qtmVersion *QTMVersion

	// Unicore
	unicoreVersion *UnicoreVersion
}

func (gps *Gps) GetUbxVersion() *UBXVer {
	return gps.ubxVersion
}

func (gps *Gps) GetQtmVersion() *QTMVersion {
	return gps.qtmVersion
}

func (gps *Gps) GetUnicoreVersion() *UnicoreVersion {
	return gps.unicoreVersion
}

func NewGps(reader io.Reader, writer io.Writer, flushCallBack func()) (*Gps, error) {
	gps := &Gps{
		Messages:      make([]any, 0, 100),
		reader:        reader,
		writer:        writer,
		flushCallBack: flushCallBack,
		satMap:        make(map[satKey]SatInfo, 20),
	}
	gps.GpsSumData.init()
	return gps, nil
}

func (gps *Gps) parseFloat32(s string) float32 {
	f, err := strconv.ParseFloat(s, 64)
	if err == nil {
		return float32(f)
	} else {
		return float32(math.NaN())
	}
}

func (gps *Gps) parseInt(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return -1
	}
	return n
}

func (gps *Gps) SendNotify(val any) {
	if gps.notify != nil {
		select {
		case gps.notify <- val:
		default:
			log.Println("Notification channel blocked, skipping frame.")
		}
	}
}

func (gps *Gps) parseLatitude(s string) float64 {
	if len(s) < 3 {
		return math.NaN()
	}
	dd, err := strconv.Atoi(s[:2])
	if err != nil {
		return math.NaN()
	}
	mm, err := strconv.ParseFloat(s[2:], 64)
	if err != nil {
		return math.NaN()
	}
	return float64(dd) + mm/60.0
}

func (gps *Gps) parseLongitude(s string) float64 {
	if len(s) < 4 {
		return math.NaN()
	}
	dd, err := strconv.Atoi(s[:3])
	if err != nil {
		return math.NaN()
	}
	mm, err := strconv.ParseFloat(s[3:], 64)
	if err != nil {
		return math.NaN()
	}
	return float64(dd) + mm/60.0
}

func (gps *Gps) buildNmeaCmd(s string) string {
	s = strings.TrimPrefix(strings.TrimSpace(s), "$")
	idx := strings.IndexByte(s, '*')
	if idx != -1 {
		s = s[:idx]
	}

	var cSum byte
	for i := 0; i < len(s); i++ {
		cSum ^= s[i]
	}

	return fmt.Sprintf("$%s*%02X\r\n", s, cSum)
}

func (gps *Gps) verifyNmeaChecksum(s string) ([]string, error) {
	s = strings.TrimSpace(s)
	length := len(s)
	if length < 4 {
		return nil, fmt.Errorf("empty or invalid string")
	}
	if s[0] != '$' || s[length-3] != '*' {
		return nil, fmt.Errorf("incomplete")
	}
	line, crc, ok := strings.Cut(s[:length], "*")
	if !ok {
		return nil, fmt.Errorf("* not found")
	}
	sArray := strings.Split(line, ",")
	var cSum byte = 0
	for i := 1; i < len(line); i++ {
		cSum ^= line[i]
	}
	c, err := strconv.ParseUint(crc, 16, 8)
	if err != nil {
		return nil, err
	}
	if byte(c) != byte(cSum) {
		return nil, fmt.Errorf("checksum mismatch %v / %v", c, cSum)
	}
	return sArray, nil
}

func (gps *Gps) StoreFloat64InAtomic(v float64, a *atomic.Uint64) {
	if math.IsNaN(v) {
		return
	}
	a.Store(math.Float64bits(v))
}

func (gps *Gps) StoreFloat32InAtomic(v float32, a *atomic.Uint32) {
	if math.IsNaN(float64(v)) {
		return
	}
	a.Store(math.Float32bits(v))
}

func (gps *Gps) StoreIntInAtomic(v int, a *atomic.Uint32) {
	if v < 0 {
		return
	}
	a.Store(uint32(v))
}

func (gps *Gps) StoreTimeInAtomic(v time.Time, a *atomic.Value) {
	if v.IsZero() {
		return
	}
	a.Store(v)
}

func (gps *Gps) LoadTimeFromAtomic(a *atomic.Value) time.Time {
	var td time.Time
	v := a.Load()
	if v != nil {
		t, ok := v.(time.Time)
		if ok {
			td = t
		}
	}
	return td
}

func (gps *Gps) UpdateTimeInAtomic(t time.Time, a *atomic.Value) {
	told := gps.LoadTimeFromAtomic(a)
	t = time.Date(told.Year(), told.Month(), told.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), time.UTC)
	gps.StoreTimeInAtomic(t, a)
}

func (gps *Gps) LoadStringSliceFromAtomic(a *atomic.Value) []string {
	var s []string
	v := a.Load()
	if v != nil {
		t, ok := v.([]string)
		if ok {
			s = t
		}
	}
	return s
}

func (gps *Gps) AddStringToSliceInAtomic(msg string, maxNum int, a *atomic.Value) {
	if msg != "" {
		sl := gps.LoadStringSliceFromAtomic(a)
		l := min(maxNum, len(sl)+1)
		nsl := make([]string, l)
		if len(sl) > 0 {
			if len(sl) >= maxNum {
				copy(nsl, sl[1:])
			} else {
				copy(nsl, sl)
			}
		}
		nsl[len(nsl)-1] = msg
		a.Store(nsl)
	}
}

func (gps *Gps) parseGGA(sArray []string) (*GGA, error) {
	l := len(sArray)
	if l != 15 {
		return nil, fmt.Errorf("unexpected number of fields")
	}

	g := GGA{
		TalkerId: sArray[0][1:3],
	}

	t, err := time.Parse("150405.999", sArray[1])
	if err == nil {
		g.Time = t
	}

	g.Latitude = gps.parseLatitude(sArray[2])
	if sArray[3] == "S" {
		g.Latitude = -g.Latitude
	}

	g.Longitude = gps.parseLongitude(sArray[4])
	if sArray[5] == "W" {
		g.Longitude = -g.Longitude
	}

	g.Quality = Quality(gps.parseInt(sArray[6]))

	g.NumSats = gps.parseInt(sArray[7])

	g.HDop = gps.parseFloat32(sArray[8])

	g.Altitude = gps.parseFloat32(sArray[9])

	g.AltSep = gps.parseFloat32(sArray[11])

	g.DiffAge = gps.parseFloat32(sArray[13])

	g.DiffStationId = gps.parseInt(sArray[14])

	return &g, nil
}

func (gps *Gps) getQualityFromLetter(s string) Quality {
	switch s {
	case "A":
		return NormalFix
	case "N":
		return NotFix
	case "E":
		return Estimated
	case "D":
		return DiffFix
	case "F", "P":
		return RTKFloat
	case "R":
		return RTKFix
	}
	return -1
}

func (gps *Gps) parseRMC(sArray []string) (*RMC, error) {
	l := len(sArray)
	if l != 14 && l != 13 {
		return nil, fmt.Errorf("unexpected number of fields")
	}

	r := RMC{
		TalkerId: sArray[0][1:3],
	}

	t, err := time.Parse("150405.999", sArray[1])
	if err == nil {
		r.DateTime = t
	}

	if sArray[2] == "A" {
		r.Valid = true
	}

	r.Latitude = gps.parseLatitude(sArray[3])
	if sArray[4] == "S" {
		r.Latitude = -r.Latitude
	}

	r.Longitude = gps.parseLongitude(sArray[5])
	if sArray[6] == "W" {
		r.Longitude = -r.Longitude
	}

	r.Speed = gps.parseFloat32(sArray[7]) * KNOT_IN_MSEC

	r.CourseTrue = gps.parseFloat32(sArray[8])

	d, err := time.Parse("020106", sArray[9])
	if err == nil {
		r.DateTime = time.Date(
			d.Year(), d.Month(), d.Day(), r.DateTime.Hour(), r.DateTime.Minute(), r.DateTime.Second(), r.DateTime.Nanosecond(), time.UTC)
	}
	r.MagVar = gps.parseFloat32(sArray[10])
	if sArray[11] == "W" {
		r.MagVar = -r.MagVar
	}

	r.Quality = gps.getQualityFromLetter(sArray[12])

	return &r, nil
}

func (gps *Gps) parseGLL(sArray []string) (*GLL, error) {
	l := len(sArray)
	if l != 8 {
		return nil, fmt.Errorf("unexpected number of fields")
	}
	g := GLL{
		TalkerId: sArray[0][1:3],
	}

	g.Latitude = gps.parseLatitude(sArray[1])
	if sArray[2] == "S" {
		g.Latitude = -g.Latitude
	}

	g.Longitude = gps.parseLongitude(sArray[3])
	if sArray[4] == "W" {
		g.Longitude = -g.Longitude
	}

	t, err := time.Parse("150405.999", sArray[5])
	if err == nil {
		g.Time = t
	}

	if sArray[6] == "A" {
		g.Valid = true
	}

	g.Quality = gps.getQualityFromLetter(sArray[7])

	return &g, nil
}

func (gps *Gps) parseGSA(sArray []string) (*GSA, error) {
	l := len(sArray)
	if l != 19 && l != 18 {
		return nil, fmt.Errorf("unexpected number of fields")
	}
	g := GSA{
		TalkerId: sArray[0][1:3],
		SatDatas: make([]SatData, 0, 12),
	}

	if sArray[1] == "A" {
		g.OperatingMode = Automatically
	}

	g.NavMode = NavMode(gps.parseInt(sArray[2]))

	for i := range 12 {
		if sArray[3+i] != "" {
			n, err := strconv.Atoi(sArray[3+i])
			if err == nil {
				g.SatDatas = append(g.SatDatas, SatData{Id: n})
			}
		}
	}
	g.Pdop = gps.parseFloat32(sArray[15])

	g.Hdop = gps.parseFloat32(sArray[16])

	g.Vdop = gps.parseFloat32(sArray[17])

	if l > 18 {
		g.SystemId = gps.parseInt(sArray[l-1])
	}
	return &g, nil
}

func (gps *Gps) parseVTG(sArray []string) (*VTG, error) {
	l := len(sArray)
	if l != 10 {
		return nil, fmt.Errorf("unexpected number of fields")
	}
	v := VTG{
		TalkerId: sArray[0][1:3],
	}

	v.CourseTrue = gps.parseFloat32(sArray[1])

	v.CourseMag = gps.parseFloat32(sArray[3])

	v.Speed = gps.parseFloat32(sArray[5]) * KNOT_IN_MSEC

	v.Speed = gps.parseFloat32(sArray[7]) * KMH_IN_MSEC

	v.Quality = gps.getQualityFromLetter(sArray[9])

	return &v, nil
}

func (gps *Gps) parseGSV(sArray []string) (*GSV, error) {
	l := len(sArray)
	if l < 5 {
		return nil, fmt.Errorf("unexpected number of fields")
	}
	g := GSV{
		TalkerId: sArray[0][1:3],
		Sats:     make([]SatDataDetail, 0, 4),
	}

	g.MsgTotal = gps.parseInt(sArray[1])

	g.MsgNr = gps.parseInt(sArray[2])

	g.NumSat = gps.parseInt(sArray[3])

	n := (l - 5) / 4
	if (l-5)%4 != 0 {
		return nil, fmt.Errorf("invalid GSV field count: %d", l)
	}
	for i := range n {
		d := SatDataDetail{
			Id:       gps.parseInt(sArray[4+i*4]),
			Elev:     gps.parseInt(sArray[5+i*4]),
			Azimuth:  gps.parseInt(sArray[6+i*4]),
			Strength: gps.parseFloat32(sArray[7+i*4]),
		}
		g.Sats = append(g.Sats, d)
	}
	g.SignalId = gps.parseInt(sArray[l-1])

	return &g, nil
}

func (gps *Gps) parseTXT(sArray []string) (*TXT, error) {
	l := len(sArray)
	if l != 5 {
		return nil, fmt.Errorf("unexpected number of fields")
	}
	t := TXT{
		TalkerId: sArray[0][1:3],
	}

	t.MsgTotal = gps.parseInt(sArray[1])

	t.MsgNr = gps.parseInt(sArray[2])

	t.MsgType = MsgType(gps.parseInt(sArray[3]))

	t.Txt = sArray[4]

	return &t, nil
}

func (gps *Gps) parseGST(sArray []string) (*GST, error) {
	l := len(sArray)
	if l != 9 {
		return nil, fmt.Errorf("unexpected number of fields")
	}
	g := GST{
		TalkerId: sArray[0][1:3],
	}

	t, err := time.Parse("150405.999", sArray[1])
	if err == nil {
		g.Time = t
	}

	g.Rms = gps.parseFloat32(sArray[2])

	g.StdMajor = gps.parseFloat32(sArray[3])

	g.StdMinor = gps.parseFloat32(sArray[4])

	g.Orientation = gps.parseFloat32(sArray[5])

	g.StdLatitude = gps.parseFloat32(sArray[6])

	g.StdLongitude = gps.parseFloat32(sArray[7])

	g.StdAltitude = gps.parseFloat32(sArray[8])

	return &g, nil
}

func (gps *Gps) appendMessage(msg any) {
	if len(gps.Messages) < cap(gps.Messages) {
		gps.Messages = append(gps.Messages, msg)
	} else {
		copy(gps.Messages, gps.Messages[1:])
		gps.Messages[len(gps.Messages)-1] = msg
	}
}

func (gps *Gps) parseNmea(line string) {
	if gps.Trace {
		log.Printf("Line: %s", line)
	}
	sArray, err := gps.verifyNmeaChecksum(line)
	if err != nil {
		log.Printf("!!!!! ----- Checksum error %v ----- !!!!!", err)
		gps.GpsSumData.Errors.Add(1)
		return
	}
	// log.Printf("Token: %s", sArray[0])
	if len(sArray[0]) > 3 {
		switch sArray[0][3:] {
		case "GGA":
			gga, err := gps.parseGGA(sArray)
			if err == nil {
				gps.appendMessage(gga)

				gps.UpdateTimeInAtomic(gga.Time, &gps.GpsSumData.Time)
				gps.StoreFloat64InAtomic(gga.Latitude, &gps.GpsSumData.Latitude)
				gps.StoreFloat64InAtomic(gga.Longitude, &gps.GpsSumData.Longitude)
				gps.StoreIntInAtomic(int(gga.Quality), &gps.GpsSumData.QualityGGA)
				gps.StoreIntInAtomic(gga.NumSats, &gps.GpsSumData.NumSats)
				gps.StoreFloat32InAtomic(gga.HDop, &gps.GpsSumData.HDop)
				gps.StoreFloat32InAtomic(gga.Altitude, &gps.GpsSumData.Altitude)
				gps.StoreFloat32InAtomic(gga.AltSep, &gps.GpsSumData.AltSep)
				gps.StoreFloat32InAtomic(gga.DiffAge, &gps.GpsSumData.DiffAge)
				gps.StoreIntInAtomic(gga.DiffStationId, &gps.GpsSumData.DiffStationId)
				gps.GpsSumData.Sentences.Add(1)

				gps.SendNotify(gga)
			}

		case "RMC":
			rmc, err := gps.parseRMC(sArray)
			if err == nil {
				gps.appendMessage(rmc)

				if rmc.Valid {
					gps.StoreTimeInAtomic(rmc.DateTime, &gps.GpsSumData.Time)
				}
				gps.StoreFloat64InAtomic(rmc.Latitude, &gps.GpsSumData.Latitude)
				gps.StoreFloat64InAtomic(rmc.Longitude, &gps.GpsSumData.Longitude)
				gps.StoreFloat32InAtomic(rmc.Speed, &gps.GpsSumData.Speed)
				gps.StoreFloat32InAtomic(rmc.CourseTrue, &gps.GpsSumData.CourseTrue)
				gps.StoreFloat32InAtomic(rmc.MagVar, &gps.GpsSumData.MagVar)
				gps.StoreIntInAtomic(int(rmc.Quality), &gps.GpsSumData.QualityRMC)
				gps.updateQuality()

				gps.GpsSumData.Sentences.Add(1)

				gps.SendNotify(rmc)
			}

		case "GLL":
			gll, err := gps.parseGLL(sArray)
			if err == nil {
				gps.appendMessage(gll)

				if gll.Valid {
					gps.UpdateTimeInAtomic(gll.Time, &gps.GpsSumData.Time)
					gps.StoreFloat64InAtomic(gll.Latitude, &gps.GpsSumData.Latitude)
					gps.StoreFloat64InAtomic(gll.Longitude, &gps.GpsSumData.Longitude)
					gps.StoreIntInAtomic(int(gll.Quality), &gps.GpsSumData.QualityGLL)
					gps.updateQuality()
				}
				gps.GpsSumData.Sentences.Add(1)

				gps.SendNotify(gll)
			}

		case "GSA":
			gsa, err := gps.parseGSA(sArray)
			if err == nil {
				gps.appendMessage(gsa)

				gps.StoreIntInAtomic(int(gsa.NavMode), &gps.GpsSumData.NavMode)
				gps.StoreFloat32InAtomic(gsa.Pdop, &gps.GpsSumData.PDop)
				gps.StoreFloat32InAtomic(gsa.Vdop, &gps.GpsSumData.VDop)
				gps.StoreFloat32InAtomic(gsa.Hdop, &gps.GpsSumData.HDop)

				gps.satInfoLock.Lock()
				for _, item := range gsa.SatDatas {
					key := satKey{
						id:      item.Id,
						network: gsa.getNetwork(&item),
					}
					info, ok := gps.satMap[key]
					if !ok {
						info = SatInfo{
							Id:       item.Id,
							Network:  key.network,
							Strength: make(map[SignalId]StrengthValue, 5),
							Azimuth:  -1,
							Elev:     -1,
						}
					}
					info.Used = true
					now := time.Now()
					info.LastUsedUpdate = now
					info.LastUpdate = now

					gps.satMap[key] = info
				}
				gps.satInfoLock.Unlock()
				gps.GpsSumData.Sentences.Add(1)

				gps.SendNotify(gsa)
			}

		case "VTG":
			vtg, err := gps.parseVTG(sArray)
			if err == nil {
				gps.appendMessage(vtg)

				gps.StoreFloat32InAtomic(vtg.CourseTrue, &gps.GpsSumData.CourseTrue)
				gps.StoreFloat32InAtomic(vtg.Speed, &gps.GpsSumData.Speed)
				gps.StoreIntInAtomic(int(vtg.Quality), &gps.GpsSumData.QualityVTG)
				gps.updateQuality()
				gps.GpsSumData.Sentences.Add(1)

				gps.SendNotify(vtg)
			}

		case "GSV":
			gsv, err := gps.parseGSV(sArray)
			if err == nil {
				gps.appendMessage(gsv)
				gps.satInfoLock.Lock()
				for _, item := range gsv.Sats {
					key := satKey{
						id:      item.Id,
						network: gsv.getNetwork(&item),
					}
					info, ok := gps.satMap[key]
					if !ok {
						info = SatInfo{
							Id:       item.Id,
							Network:  key.network,
							Strength: make(map[SignalId]StrengthValue, 5),
						}
					}
					info.Strength[GetSignalId(gsv.SignalId, key.network)] = StrengthValue{Val: item.Strength}
					info.Elev = item.Elev
					info.Azimuth = item.Azimuth
					info.LastUpdate = time.Now()
					gps.satMap[key] = info
				}
				gps.satInfoLock.Unlock()
				gps.GpsSumData.Sentences.Add(1)

				gps.SendNotify(gsv)
			}

		case "TXT":
			txt, err := gps.parseTXT(sArray)
			if err == nil {
				gps.appendMessage(txt)
				gps.AddStringToSliceInAtomic(txt.Txt, 20, &gps.GpsSumData.Messages)
				gps.GpsSumData.Sentences.Add(1)

				gps.SendNotify(txt)
			}

		case "GST":
			gst, err := gps.parseGST(sArray)
			if err == nil {
				gps.appendMessage(gst)

				gps.UpdateTimeInAtomic(gst.Time, &gps.GpsSumData.Time)
				gps.StoreFloat32InAtomic(gst.Rms, &gps.GpsSumData.Rms)
				gps.StoreFloat32InAtomic(gst.StdMajor, &gps.GpsSumData.StdMajor)
				gps.StoreFloat32InAtomic(gst.StdMinor, &gps.GpsSumData.StdMinor)
				gps.StoreFloat32InAtomic(gst.Orientation, &gps.GpsSumData.Orientation)
				gps.StoreFloat32InAtomic(gst.StdLatitude, &gps.GpsSumData.StdLatitude)
				gps.StoreFloat32InAtomic(gst.StdLongitude, &gps.GpsSumData.StdLongitude)
				gps.StoreFloat32InAtomic(gst.StdAltitude, &gps.GpsSumData.StdAltitude)
				gps.GpsSumData.Sentences.Add(1)

				gps.SendNotify(gst)
			}

		default:
			if sArray[0][1:2] == "P" {
				token := sArray[0][2:]
				switch {
				case strings.HasPrefix(token, "AIR"): // Airoha
					log.Printf("Airoha private token '%s' - %v", sArray[0], sArray)

				case strings.HasPrefix(token, "QTM"): // Quectel
					log.Printf("Quectel private token '%s' - %v", sArray[0], sArray)
					switch token {
					case "QTMVERNO", "QTMVERN":
						// Quectel version
						log.Printf("Queltec version %v", sArray[1:])
						v, err := gps.qtmParseVersion(sArray[1:])
						if err != nil {
							log.Printf("Unable to parse Queltec version !")
						} else {
							gps.SendNotify(*v)
							gps.qtmVersion = v
						}
					}

				case strings.HasPrefix(token, "UBX"): // u-blox
					log.Printf("u-blox private token '%s - %v'", sArray[0], sArray)

				case strings.HasPrefix(token, "MTK"): // MediaTek
					log.Printf("MediaTek private token '%s - %v'", sArray[0], sArray)

				default:
					log.Printf("Unkwon private token '%s - %v'", sArray[0], sArray)
				}

				gps.GpsSumData.Sentences.Add(1)
			} else {
				log.Printf("Unknownn token: %s", sArray[0])
			}
		}
	} else {
		log.Printf("No GPS token: %v", sArray)
	}
}

// UBX stuff
func (gps *Gps) ubxChecksum(data []byte) (byte, byte) {
	var ckA, ckB byte
	for _, b := range data {
		ckA += b
		ckB += ckA
	}
	return ckA, ckB
}

type UBXConfig struct {
	Key   uint32
	Value uint32
}

func (gps *Gps) UBXSendConfig(layer byte, configs ...UBXConfig) error {
	payload := []byte{
		0x00,  // Version
		layer, // Layer
		0x00,
		0x00,
	}

	for _, cfg := range configs {
		sizeGroup := (cfg.Key >> 28) & 0x0F

		var valueSize int
		switch sizeGroup {
		case 0x01, 0x02:
			valueSize = 1
		case 0x03:
			valueSize = 2
		case 0x04:
			valueSize = 4
		case 0x05:
			valueSize = 8
		default:
			return fmt.Errorf("unknown UBX config key size: %08X", cfg.Key)
		}

		for i := 0; i < 4; i++ {
			payload = append(payload, byte(cfg.Key>>(8*i)))
		}

		for i := 0; i < valueSize; i++ {
			payload = append(payload, byte(cfg.Value>>(8*i)))
		}
	}

	header := []byte{
		0xB5, 0x62,
		0x06, 0x8A,
		byte(len(payload)),
		byte(len(payload) >> 8),
	}

	packet := append(header, payload...)
	cka, ckb := gps.ubxChecksum(packet[2:])
	packet = append(packet, cka, ckb)

	_, err := gps.writer.Write(packet)
	return err
}

func (gps *Gps) SendUBXVerRequest() error {
	packet := []byte{
		0xB5, 0x62, // Sync
		0x0A, 0x04, // MON-VER
		0x00, 0x00, // Payload-Länge
	}
	cka, ckb := gps.ubxChecksum(packet[2:])
	packet = append(packet, cka, ckb)
	_, err := gps.writer.Write(packet)
	return err
}

type UBXModel int

const (
	UBX_UNKNOWN UBXModel = iota
	UBX_M9
	UBX_M10
)

func (model UBXModel) MarshalText() (text []byte, err error) {
	switch model {
	case UBX_UNKNOWN:
		return []byte("UNKNOWN"), nil
	case UBX_M9:
		return []byte("M9"), nil
	case UBX_M10:
		return []byte("M10"), nil
	default:
		return fmt.Appendf(nil, "MODEL_%d", model), nil

	}
}

type UBXVer struct {
	SwVersion  string   `json:"sver"`
	HwVersion  string   `json:"hver"`
	Extensions []string `json:"ext"`
	ModelStr   string   `json:"model_str"`
	Model      UBXModel `json:"model"`
}

func (v *UBXVer) Print() {
	log.Printf("UBX version:")
	log.Printf("  Model: %v", v.Model)
	log.Printf("  UBXModel: %d", v.Model)
	log.Printf("  Extensions: %v", v.Extensions)
	log.Printf("  SW version: %s", v.SwVersion)
	log.Printf("  HW version: %s", v.HwVersion)
	log.Printf("  Extensions: %v", v.Extensions)
}

// Never worked !!! - binary rubbish
func (gps *Gps) parseUBXNavSig(buf []byte) {
	n := buf[5]
	for i := range n {
		offset := 8 + i*16
		signalId := buf[2+offset]
		log.Printf("%d %d %d", buf[offset], signalId, buf[1+offset])
		if buf[offset] == 3 && signalId == 6 { // BeiDou - B1C
			satId := buf[1+offset]
			strength := buf[6+offset]
			key := satKey{
				network: NetworkBeiDou,
				id:      int(satId),
			}
			gps.satInfoLock.Lock()
			entry, ok := gps.satMap[key]
			if ok {
				entry.Strength[GetSignalId(int(signalId), NetworkBeiDou)] = StrengthValue{Val: float32(strength)}
			}
			gps.satInfoLock.Unlock()
		}
	}
}

// Never worked !!! - binary rubbish
func (gps *Gps) parseUBXNavSat(buf []byte) {
	n := buf[5]
	for i := range n {
		offset := 8 + i*12
		log.Printf("%d", buf[offset])
		if buf[offset] == 3 { // BeiDou
			satId := buf[1+offset]
			strength := buf[2+offset]
			key := satKey{
				network: NetworkBeiDou,
				id:      int(satId),
			}
			gps.satInfoLock.Lock()
			entry, ok := gps.satMap[key]
			if ok {
				entry.Strength[GetSignalId(int(BEIDOU_B1C), NetworkBeiDou)] = StrengthValue{Val: float32(strength)}
			}
			gps.satInfoLock.Unlock()
		}
	}
}

func (gps *Gps) parseUBXVer(payLoad []byte) (*UBXVer, error) {
	if len(payLoad) < 40 || (len(payLoad)-40)%30 != 0 {
		return nil, fmt.Errorf("invalid MON-VER payload length: %d", len(payLoad))
	}

	mon := &UBXVer{
		SwVersion: strings.TrimRight(string(payLoad[0:30]), "\x00"),
		HwVersion: strings.TrimRight(string(payLoad[30:40]), "\x00"),
	}

	for i := 40; i+30 <= len(payLoad); i += 30 {
		ext := strings.TrimRight(string(payLoad[i:i+30]), "\x00")
		if ext != "" {
			mon.Extensions = append(mon.Extensions, ext)
		}
	}

	for _, ext := range mon.Extensions {
		after, ok := strings.CutPrefix(ext, "MOD=")
		if ok {
			mon.ModelStr = after
			break
		}
	}
	swUpper := strings.ToUpper(mon.SwVersion)
	hwUpper := strings.ToUpper(mon.HwVersion)
	modUpper := strings.ToUpper(mon.ModelStr)

	switch {
	case strings.Contains(modUpper, "M9"):
		mon.Model = UBX_M9

	case strings.Contains(modUpper, "M10"):
		mon.Model = UBX_M10

	// Erkennung über die offizielle u-blox Hardware-Generations-ID für M10
	case hwUpper == "00100000":
		mon.Model = UBX_M10

	// Erweiterter Fallback für ältere/spezifische M10 ROM-Revisionen
	case hwUpper == "000A0000" && (strings.Contains(swUpper, "SPG 5.10") || strings.Contains(swUpper, "SPG 5.1")):
		mon.Model = UBX_M10

	default:
		mon.Model = UBX_UNKNOWN
	}
	return mon, nil
}

func (gps *Gps) sendUBXCfg() {
	gps.UBXSendConfig(0x01,
		// UBXConfig{Key: 0x40520001, Value: 115200},
		UBXConfig{Key: 0x20930007, Value: 1}, // Extended einschalten
		UBXConfig{Key: 0x209100d4, Value: 1}, // GST einschalten
	)

	switch gps.ubxVersion.Model {
	case UBX_M9:
		gps.UBXSendConfig(0x01,
			UBXConfig{Key: 0x20930001, Value: 41}, // NMEA 4.10
			UBXConfig{Key: 0x209100b7, Value: 1},  // VTG einschalten
			// UBXConfig{Key: 0x209100b2, Value: 1}, // GNS einschalten ???
			UBXConfig{Key: 0x20910087, Value: 7}, // TXT einschalten
		)
	case UBX_M10:
		// Switch on GLONASS !!
		gps.UBXSendConfig(0x01,
			UBXConfig{Key: 0x20930001, Value: 42}, // NMEA 4.11
			// UBXConfig{Key: 0x209100d4, Value: 1}, // VTG einschalten
			UBXConfig{Key: 0x10310022, Value: 1}, // BDS ein
			UBXConfig{Key: 0x1031000d, Value: 0}, // BDS_B1_ENA aus
			UBXConfig{Key: 0x1031000f, Value: 1}, // BDS_B1C_ENA ein
			UBXConfig{Key: 0x10310018, Value: 1}, // GLO_L1_ENA ein
			UBXConfig{Key: 0x10310025, Value: 1}, // GLO_ENA ein
			// UBXConfig{Key: 0x20910346, Value: 1}, // nav-sig
			// UBXConfig{Key: 0x20910016, Value: 1}, // nav-sat
		)
	}
}

// Quectel staff
type QTMModel int

const (
	QTM_UNKNOWN QTMModel = iota
	QTM_LC29HAA
	QTM_LC29HAI
	QTM_LC29HBA
	QTM_LC29HBS
	QTM_LC29HCA
	QTM_LC29HDA
	QTM_LC29HEA
	QTM_LG290P // does not work !!!
)

func (model QTMModel) MarshalText() (text []byte, err error) {
	switch model {
	case QTM_UNKNOWN:
		return []byte("UNKNOWN"), nil
	case QTM_LC29HAA:
		return []byte("LC29HAA"), nil
	case QTM_LC29HAI:
		return []byte("LC29HAI"), nil
	case QTM_LC29HBA:
		return []byte("LC29HBA"), nil
	case QTM_LC29HBS:
		return []byte("LC29HBS"), nil
	case QTM_LC29HCA:
		return []byte("LC29HCA"), nil
	case QTM_LC29HDA:
		return []byte("LC29HDA"), nil
	case QTM_LC29HEA:
		return []byte("LC29HEA"), nil
	case QTM_LG290P:
		return []byte("LG290P"), nil
	default:
		return fmt.Appendf(nil, "%d", model), nil
	}
}

type QTMVersion struct {
	Model        QTMModel  `json:"model"`
	Firmware     string    `json:"fw"`
	FirmwareDate time.Time `json:"fw_dt"`
}

func (v *QTMVersion) Print() {
	log.Printf("QTM version:")
	log.Printf("  Model: %v", v.Model)
	log.Printf("  Firmware: %s", v.Firmware)
	log.Printf("  Firmware date: %v", v.FirmwareDate)
}

func (gps *Gps) qtmParseVersion(sArray []string) (*QTMVersion, error) {
	// Beispiel sArray: ["LC29HEANR11A03S_RSA", "2023/10/31", "16:52:14*2B"]
	if len(sArray) < 3 {
		return nil, fmt.Errorf("zu wenige Felder in PQTMVERNO")
	}

	var ver QTMVersion
	fullVer := sArray[0]
	if len(fullVer) >= 7 {
		switch fullVer[:7] {
		case "LC29HAA":
			ver.Model = QTM_LC29HAA
			ver.Firmware = fullVer[7:]
		case "LC29HAI":
			ver.Model = QTM_LC29HAI
			ver.Firmware = fullVer[7:]
		case "LC29HBA":
			ver.Model = QTM_LC29HBA
			ver.Firmware = fullVer[7:]
		case "LC29HBS":
			ver.Model = QTM_LC29HBS
			ver.Firmware = fullVer[7:]
		case "LC29HCA":
			ver.Model = QTM_LC29HCA
			ver.Firmware = fullVer[7:]
		case "LC29HDA":
			ver.Model = QTM_LC29HDA
			ver.Firmware = fullVer[7:]
		case "LC29HEA":
			ver.Model = QTM_LC29HEA
			ver.Firmware = fullVer[7:]
		case "LG290P0":
			ver.Model = QTM_LG290P
			if len(fullVer) >= 10 {
				ver.Firmware = fullVer[:7] + fullVer[10:] // Entfernt "3AA" bzw. "1AA" für das spätere fullVer[7:]
			}
		default:
			ver.Model = QTM_UNKNOWN
		}
	}

	timeStr := sArray[2]
	idx := strings.Index(timeStr, "*")
	if idx != -1 {
		timeStr = timeStr[:idx]
	}

	// 3. Datum und Uhrzeit kombinieren und parsen (in UTC)
	dateTimeStr := sArray[1] + " " + timeStr
	parsedTime, err := time.Parse("2006/01/02 15:04:05", dateTimeStr)
	if err != nil {
		return nil, fmt.Errorf("Datum konnte nicht geparst werden: %w", err)
	}
	ver.FirmwareDate = parsedTime

	return &ver, nil
}

func (gps *Gps) qtmSwitchOffPPS() error {
	if gps.qtmVersion != nil {
		s := ""
		switch gps.qtmVersion.Model {
		case QTM_LG290P:
			s = "$PQTMCFGPPS,1,0"
		default:
			s = "$PAIR752,0,100"
			// s = "$PQTMCFGPPS,R,1"
		}
		if s == "" {
			return fmt.Errorf("unavailable")
		}
		_, err := gps.writer.Write([]byte(gps.buildNmeaCmd(s)))
		return err
	}
	return fmt.Errorf("no version information available")
}

func (gps *Gps) qtmSwitchOnGST() error {
	if gps.qtmVersion != nil {
		s := ""
		switch gps.qtmVersion.Model {
		case QTM_LC29HAA, QTM_LC29HAI:
			s = "$PAIR062,8,1"
		case QTM_LC29HDA:
			s = "$PQTMCFGMSGRATE,W,GST,1"
		case QTM_LG290P:
			s = "$PQTMCFGMSGRATE,W,GST,1"

		default:
			// BA, BS, CA, EA und UNKNOWN unterstützen kein GST
			return fmt.Errorf("no GST support")
		}
		if s != "" {
			_, err := gps.writer.Write([]byte(gps.buildNmeaCmd(s)))
			return err
		}
	}
	return fmt.Errorf("no version information available")
}

func (gps *Gps) qtmSetUpdateRate() error {
	if gps.qtmVersion != nil {
		s := ""
		switch gps.qtmVersion.Model {
		case QTM_LC29HAA, QTM_LC29HEA:
			s = "$PAIR050,1000"
		case QTM_LG290P:
			s = "$PQTMCFGFIXRATE,W,1000"
		default:
			return fmt.Errorf("no support")
		}
		if s != "" {
			_, err := gps.writer.Write([]byte(gps.buildNmeaCmd(s)))
			if err != nil {
				return err
			}
			time.Sleep(250 * time.Millisecond)
			err = gps.qtmSaveQtm()
			if err != nil {
				return err
			}
			return gps.qtmReboot()
		}
	}
	return fmt.Errorf("no version information available")
}

func (gps *Gps) qtmReboot() error {
	switch gps.qtmVersion.Model {
	case QTM_LG290P:
		return gps.qtmRebootQtm()
	default:
		return gps.qtmRebootPair()
	}
}

func (gps *Gps) qtmRebootPair() error {
	if gps.qtmVersion != nil {
		_, err := gps.writer.Write([]byte(gps.buildNmeaCmd("$PAIR023")))
		if err != nil {
			return err
		}
		time.Sleep(250 * time.Millisecond)
		return nil
	}
	return fmt.Errorf("version not available")
}

func (gps *Gps) qtmRebootQtm() error {
	if gps.qtmVersion != nil {
		_, err := gps.writer.Write([]byte(gps.buildNmeaCmd("$PQTMSRR")))
		if err != nil {
			return err
		}
		time.Sleep(250 * time.Millisecond)
		return nil
	}
	return fmt.Errorf("version not available")
}

func (gps *Gps) qtmStop() error {
	if gps.qtmVersion != nil {
		_, err := gps.writer.Write([]byte(gps.buildNmeaCmd("$PQTMGNSSSTOP")))
		if err != nil {
			return err
		}
		time.Sleep(250 * time.Millisecond)
		return nil
	}
	return fmt.Errorf("version not available")
}

func (gps *Gps) qtmSave() error {
	switch gps.qtmVersion.Model {
	case QTM_LG290P:
		return gps.qtmSaveQtm()
	default:
		return gps.qtmSavePair()
	}
}

func (gps *Gps) qtmSavePair() error {
	if gps.qtmVersion != nil {
		_, err := gps.writer.Write([]byte(gps.buildNmeaCmd("$PAIR513")))
		if err != nil {
			return err
		}
		time.Sleep(250 * time.Millisecond)
		return nil
	}
	return fmt.Errorf("version not available")
}

func (gps *Gps) qtmSaveQtm() error {
	if gps.qtmVersion != nil {
		_, err := gps.writer.Write([]byte(gps.buildNmeaCmd("$PQTMSAVEPAR")))
		if err != nil {
			return err
		}
		time.Sleep(250 * time.Millisecond)
		return nil
	}
	return fmt.Errorf("version not available")
}

func (gps *Gps) qtmSetBaudrate(baudRate int) error {
	if gps.qtmVersion != nil {
		str := ""
		saveReboot := false
		switch gps.qtmVersion.Model {
		case QTM_LG290P:
			gps.qtmStop()
			str = fmt.Sprintf("PQTMCFGUART,W,%d,8,0,1,0", baudRate)
			saveReboot = true
		default:
			str = fmt.Sprintf("$PAIR864,0,0,%d", baudRate)
			saveReboot = true
		}
		if str == "" {
			return fmt.Errorf("unknown")
		}
		_, err := gps.writer.Write([]byte(gps.buildNmeaCmd(str)))
		if err != nil {
			return err
		}
		if saveReboot {
			time.Sleep(250 * time.Millisecond)
			err = gps.qtmSave()
			if err != nil {
				return err
			}
			time.Sleep(250 * time.Millisecond)
			return gps.qtmReboot()
		}
		return nil
	}
	return fmt.Errorf("version not available")
}

func (gps *Gps) qtmSetSatCfg() error {
	if gps.qtmVersion != nil {
		str := ""
		switch gps.qtmVersion.Model {
		case QTM_LC29HAA, QTM_LG290P:
			str = "$PQTMCFGCNST,W,1,1,1,1,1,1" // all
		case QTM_LC29HBA, QTM_LC29HCA, QTM_LC29HDA, QTM_LC29HEA:
			str = "$PQTMCFGCNST,W,1,1,1,1,1,0"
		}

		if str != "" {
			_, err := gps.writer.Write([]byte(gps.buildNmeaCmd(str)))
			if err != nil {
				return err
			}
			time.Sleep(250 * time.Millisecond)
			err = gps.qtmSaveQtm()
			if err != nil {
				return err
			}
			return gps.qtmReboot()
		} else {
			return fmt.Errorf("not available")
		}
	} else {
		return fmt.Errorf("not version available")
	}
}

func (gps *Gps) qtmGetSatCfg() error {
	if gps.qtmVersion != nil {
		_, err := gps.writer.Write([]byte(gps.buildNmeaCmd("$PQTMCFGCNST,R")))
		if err != nil {
			return err
		}
	} else {
		return fmt.Errorf("version not available")
	}
	return nil
}

func (gps *Gps) qtmGetNavMode() error {
	if gps.qtmVersion != nil {
		_, err := gps.writer.Write([]byte(gps.buildNmeaCmd("$PAIR081")))
		if err != nil {
			return err
		}
	} else {
		return fmt.Errorf("version not available")
	}
	return nil
}

func (gps *Gps) qtmSetNavMode(mode int) error {
	if gps.qtmVersion != nil {
		_, err := gps.writer.Write([]byte(gps.buildNmeaCmd(fmt.Sprintf("$PAIR080, %d", mode))))
		if err != nil {
			return err
		}
	} else {
		return fmt.Errorf("version not available")
	}
	return nil
}

func (gps *Gps) qtmSendCfg() {
	// gps.qtmSetUpdateRate()
	// gps.qtmSetBaudrate(115200)
	// gps.qtmSetSatCfg()
	gps.qtmGetSatCfg()
	// gps.qtmGetNavMode()

	gps.qtmSwitchOnGST()
	gps.qtmSwitchOffPPS()
}

// END

// BEGIN - Unicore
type UnicoreModel int

const (
	UNIC_UNKNOWN UnicoreModel = iota
	UNIC_980
)

func (model UnicoreModel) MarshalText() (text []byte, err error) {
	switch model {
	case UNIC_UNKNOWN:
		return []byte("UNKNOWN"), nil
	case UNIC_980:
		return []byte("UM980"), nil
	default:
		return fmt.Appendf(nil, "%d", model), nil
	}
}

type UnicoreVersion struct {
	Model        UnicoreModel `json:"model"`
	Firmware     string       `json:"fw"`
	FirmwareDate time.Time    `json:"fw_dt"`
}

func (v *UnicoreVersion) Print() {
	log.Printf("Unicore version:")
	log.Printf("  Model: %v", v.Model)
	log.Printf("  Firmware    : %s", v.Firmware)
	log.Printf("  FirmwareDate: %v", v.FirmwareDate)
}

func (gps *Gps) unicoreParseVersion(sArray []string) (*UnicoreVersion, error) {
	if len(sArray) < 15 {
		return nil, fmt.Errorf("unicore VERSIONA: expected at least 10 fields, got %d", len(sArray))
	}

	model := UNIC_UNKNOWN
	sArray2 := strings.Split(sArray[9], ";")
	if len(sArray2) < 2 {
		return nil, fmt.Errorf("no version")
	}
	switch sArray2[1] {
	case "UM980":
		model = UNIC_980
	}
	var dt time.Time
	sArray2 = strings.Split(sArray[14], "*")
	if len(sArray2) >= 2 {
		t, err := time.Parse("2006/01/02", sArray2[0])
		if err == nil {
			dt = t
		}
	}

	v := &UnicoreVersion{
		Model:        model,
		Firmware:     sArray[10],
		FirmwareDate: dt,
	}
	return v, nil
}

func (gps *Gps) unicoreVerifyCRC(line string) error {
	line = strings.TrimSpace(line)

	line = strings.TrimPrefix(line, "#")
	line = strings.TrimPrefix(line, "$")
	parts := strings.Split(line, "*")
	if len(parts) != 2 {
		return fmt.Errorf("no '*' found")
	}

	payload := parts[0]
	expectedHex := parts[1]

	expectedCRC, err := strconv.ParseUint(expectedHex, 16, 32)
	if err != nil {
		return fmt.Errorf("invalid CRC-format: %w", err)
	}

	var actualCRC uint32 = 0 // Unicore startet bei 0 (nicht 0xFFFFFFFF!)
	for i := 0; i < len(payload); i++ {
		actualCRC = crc32.IEEETable[(actualCRC^uint32(payload[i]))&0xff] ^ (actualCRC >> 8)
	}
	if actualCRC != uint32(expectedCRC) {
		return fmt.Errorf("invalid CRC")
	}
	return nil
}

func (gps *Gps) unicoreSendMsg(msg string) error {
	if gps.unicoreVersion == nil {
		return fmt.Errorf("no unicore device")
	}
	if !strings.HasSuffix(msg, "\r\n") {
		msg = msg + "\r\n"
	}
	_, err := gps.writer.Write([]byte(msg))
	time.Sleep(150 * time.Millisecond)
	return err
}

func (gps *Gps) unicoreSendCfg() {
	if gps.unicoreVersion == nil {
		return
	}
	/*
		gps.unicoreSendMsg("CONFIG SIGNALGROUP 2")
		time.Sleep(2 * time.Second)
	*/
	gps.unicoreSendMsg("CONFIG NMEA0183 V411")
	gps.unicoreSendMsg("GPVTG 1") // gibt $GNVTG aus
	gps.unicoreSendMsg("MASK 5")
	gps.unicoreSendMsg("CONFIG PPP ENABLE AUTO")
	gps.unicoreSendMsg("CONFIG PPP CONVERGE 30 50")
	gps.unicoreSendMsg("CONFIG SBAS ENABLE AUTO")
	gps.unicoreSendMsg("CONFIG SBAS TIMEOUT 1800")
	gps.unicoreSendMsg("MODE ROVER AUTOMOTIVE") // automotive mode
	gps.unicoreSendMsg("CONFIG MMP ENABLE")     // multi path

	gps.unicoreSendMsg("SAVECONFIG")

	// gps.unicoreSendMsg("MODE ROVER SURVEY") // survey mode
	// gps.unicoreSendMsg("MODE ROVER AUTOMOITIVE") // automotive mode

	// gps.unicoreSendMsg("GPGLL 1") // gibt $GNGLL aus
	gps.unicoreSendMsg("CONFIG")
	gps.unicoreSendMsg("UNILOGLIST")
	gps.unicoreSendMsg("MASK")
}

// END

func (gps *Gps) doSatMapCleanup() {
	for {
		time.Sleep(CLEAMUP_INTERVAL * time.Second)
		gps.satInfoLock.Lock()
		now := time.Now()
		for key, item := range gps.satMap {
			if now.Sub(item.LastUpdate) > SATELLITE_TIMEOUT_INTERVAL*time.Second {
				delete(gps.satMap, key)
			} else if item.Used && now.Sub(item.LastUsedUpdate) > CLEAMUP_INTERVAL*time.Second {
				item.Used = false
				gps.satMap[key] = item
			}
		}
		gps.satInfoLock.Unlock()
	}
}

func (gps *Gps) updateQuality() {
	qualities := [...]Quality{
		Quality(gps.GpsSumData.QualityGGA.Load()),
		Quality(gps.GpsSumData.QualityGLL.Load()),
		Quality(gps.GpsSumData.QualityVTG.Load()),
		Quality(gps.GpsSumData.QualityRMC.Load()),
	}
	best := NotFix
	for _, q := range qualities {
		if q.Rank() > best.Rank() {
			best = q
		}
	}
	gps.GpsSumData.Quality.Store(uint32(best))
}

/*
LG290P: does not react on commands on UART2
to chnage this it must be connected via USB anf the following sequence must be sent:

1. $PQTMGNSSSTOP*09                   (GNSS-Engine anhalten)
2. $PQTMCFGPROT,W,1,2,1,1*39         (UART2: Befehlsempfang NMEA_IN & Ausgabe NMEA_OUT aktivieren)
3. $PQTMCFGUART,W,2,115200,8,0,1,0*0F (Optional: UART2 auf 115200 Baud 8N1 umstellen)
4. $PQTMSAVEPAR*5A                   (Alles dauerhaft ins Flash speichern)
5. $PQTMSRR*4B                       (Modul neu starten -> Einstellungen ab sofort aktiv)
*/
func (gps *Gps) sendNmeaCmd(cmd string) error {
	_, err := gps.writer.Write([]byte(gps.buildNmeaCmd(cmd)))
	if err != nil {
		return err
	}
	return nil
}

func (gps *Gps) Start(notify chan<- any) {
	gps.notify = notify
	reader := bufio.NewReader(gps.reader)
	go gps.doSatMapCleanup()

	first := true
	if gps.flushCallBack != nil {
		gps.flushCallBack()
	}
	reader.Reset(gps.reader)

	var b byte
	var err error
	locked := false
	for {
		b, err = reader.ReadByte()
		if err != nil {
			log.Printf("Read failed %s", err)
			gps.SendNotify(err)
			return
		}
		switch b {
		case '#':
			// Unicore stuff
			line, err := reader.ReadString('\n')
			if err != nil {
				log.Printf("ReadString failed %s", err)
				gps.SendNotify(err)
				return
			}
			err = gps.unicoreVerifyCRC(line)
			if err != nil {
				continue
			}

			log.Printf("Unicore response %s", line)
			sArray := strings.Split(line, ",")
			if len(sArray) > 2 {
				switch sArray[0] {
				case "VERSION":
					v, err := gps.unicoreParseVersion(sArray)
					if err != nil {
						continue
					}
					gps.unicoreVersion = v
				}
			}
		case '$':
			line, err := reader.ReadString('\n')
			if err != nil {
				log.Printf("ReadString failed %s", err)
				gps.SendNotify(err)
				return
			}
			switch {
			case strings.HasPrefix(line, "command"):
				// Unicore response
				log.Printf("Unicore response %s", line)
				continue
			case strings.HasPrefix(line, "CONFIG"):
				log.Printf("Unicore config %s", line)
				continue
			default:
				line = "$" + line
				gps.parseNmea(line)
				if !locked {
					locked = true
					gps.GpsSumData.IsReady.Store(true)

					// UBX
					err := gps.SendUBXVerRequest()
					if err != nil {
						log.Printf("Send UBX version request failed %s", err)
						gps.SendNotify(err)
						return
					}
					// Quectel (LC29H, LC79H, LC76G, LC86G und LG580P)
					_, err = gps.writer.Write([]byte(gps.buildNmeaCmd("$PQTMVERNO")))
					if err != nil {
						log.Printf("Send Quectel version request failed %s", err)
						gps.SendNotify(err)
					}
					// Unicore
					_, err = gps.writer.Write([]byte("VERSION\r\n"))
					if err != nil {
						log.Printf("Send Unicore version request failed %s", err)
						gps.SendNotify(err)
					}
				} else if first {
					if gps.qtmVersion != nil {
						gps.qtmSendCfg()
						first = false
					}
					if gps.ubxVersion != nil {
						gps.sendUBXCfg()
						first = false
					}
					if gps.unicoreVersion != nil {
						gps.unicoreSendCfg()
						first = false
					}
				}
			}

		// UBX stuff
		case 0xB5:
			// UBX: zweites Synchronisationsbyte prüfen
			b2, err := reader.ReadByte()
			if err != nil {
				log.Printf("Read failed %s", err)
				gps.SendNotify(err)
				return
			}

			if b2 == 0x62 {
				// TODO: UBX-Nachricht anhand der Länge lesen
				// und Prüfsumme prüfen
				classId, err := reader.ReadByte()
				if err != nil {
					log.Printf("Read failed %s", err)
					gps.SendNotify(err)
					return
				}
				messageId, err := reader.ReadByte()
				if err != nil {
					log.Printf("Read failed %s", err)
					gps.SendNotify(err)
					return
				}
				bufLength := make([]byte, 2)
				_, err = io.ReadFull(reader, bufLength)
				if err != nil {
					log.Printf("ReadFull failed %s", err)
					gps.SendNotify(err)
					return
				}
				l := binary.LittleEndian.Uint16(bufLength)
				bufPayload := make([]byte, l)
				_, err = io.ReadFull(reader, bufPayload)
				if err != nil {
					log.Printf("ReadFull failed %s", err)
					gps.SendNotify(err)
					return
				}
				log.Printf("Class=0x%02X Message=0x%02X Length=%d Payload=% X", classId, messageId, l, bufPayload)
				// log.Printf("Payload %v", bufPayload)
				bufCrc := make([]byte, 2)
				_, err = io.ReadFull(reader, bufCrc)
				if err != nil {
					log.Printf("ReadFull failed %s", err)
					gps.SendNotify(err)
					return
				}
				data := make([]byte, 0, 4+len(bufPayload))
				data = append(data, classId, messageId)
				data = append(data, bufLength...)
				data = append(data, bufPayload...)
				ckA, ckB := gps.ubxChecksum(data)
				if bufCrc[0] != ckA || bufCrc[1] != ckB {
					log.Printf("CRC Fehler")
				} else {
					if classId == 0x0A && messageId == 0x04 {
						ver, err := gps.parseUBXVer(bufPayload)
						if err == nil {
							gps.ubxVersion = ver
							gps.ubxVersion.Print()
						}
					} else if classId == 0x01 {
						switch messageId {
						case 0x43:
							gps.parseUBXNavSig(bufPayload)
						case 0x35:
							gps.parseUBXNavSat(bufPayload)
						}
					}
				}
			}
		case '<':
			line, err := reader.ReadString('\n')
			if err != nil {
				continue
			}
			log.Printf("Unicore<: %s", line)

		default:
			//			log.Printf("Read %c", b)
		}

	}
}

func (gps *Gps) GetSattelites(used *int) []SatInfo {
	gps.satInfoLock.RLock()
	defer gps.satInfoLock.RUnlock()

	result := make([]SatInfo, 0, len(gps.satMap))
	u := 0
	for _, item := range gps.satMap {
		item.Strength = maps.Clone(item.Strength)
		if item.Used {
			u++
		}
		result = append(result, item)
	}
	if used != nil {
		*used = u
	}
	return result
}

func radians(deg float64) float64 {
	return deg * math.Pi / 180.0
}

func (gps *Gps) dist2Last(lat1, lon1, alt1, lat2, lon2, alt2 float64, useAlt bool) float64 {
	const R = 6371000.0 // Erdradius in Metern

	if math.IsNaN(lat1) || math.IsNaN(lat2) || math.IsNaN(lon1) || math.IsNaN(lon2) {
		return math.NaN()
	}

	if useAlt && (math.IsNaN(alt1) || math.IsNaN(alt2)) {
		return math.NaN()
	}

	phi1 := radians(lat1)
	phi2 := radians(lat2)
	dPhi := radians(lat2 - lat1)
	dLambda := radians(lon2 - lon1)

	a := math.Sin(dPhi/2)*math.Sin(dPhi/2) + math.Cos(phi1)*math.Cos(phi2)*math.Sin(dLambda/2)*math.Sin(dLambda/2)
	c := 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
	dist2D := R * c
	if useAlt {
		dAlt := alt2 - alt1
		return math.Sqrt(dist2D*dist2D + dAlt*dAlt)
	} else {
		return dist2D
	}
}

func (gps *Gps) IsNewPoint(minDistDiff float64, minTimeDiff time.Duration, useAlt bool) bool {
	alt1 := math.NaN()
	alt2 := math.NaN()
	if useAlt {
		alt1 = float64(math.Float32frombits(gps.GpsSumData.LastAltitude.Load()))
		alt2 = float64(math.Float32frombits(gps.GpsSumData.Altitude.Load()))
	}
	lat1 := math.Float64frombits(gps.GpsSumData.LastLatitude.Load())
	lat2 := math.Float64frombits(gps.GpsSumData.Latitude.Load())
	lon1 := math.Float64frombits(gps.GpsSumData.LastLongitude.Load())
	lon2 := math.Float64frombits(gps.GpsSumData.Longitude.Load())

	diff := gps.dist2Last(lat1, lon1, alt1, lat2, lon2, alt2, useAlt)
	now := time.Now()
	lastTime, ok := gps.GpsSumData.LastTime.Load().(time.Time)
	if !ok {
		return false
	}
	if (math.IsNaN(lat1) && !math.IsNaN(lat2)) || (math.IsNaN(lon1) && !math.IsNaN(lon2)) ||
		(!math.IsNaN(lat1) && math.IsNaN(lat2)) || (!math.IsNaN(lon1) && math.IsNaN(lon2)) ||
		(!math.IsNaN(diff) && diff >= minDistDiff) || lastTime.IsZero() || now.Sub(lastTime) >= minTimeDiff {
		if useAlt {
			gps.GpsSumData.LastAltitude.Store(math.Float32bits(float32(alt2)))
		}
		gps.GpsSumData.LastLatitude.Store(math.Float64bits(lat2))
		gps.GpsSumData.LastLongitude.Store(math.Float64bits(lon2))
		gps.GpsSumData.LastTime.Store(now)
		return true
	}
	return false
}

// PrintGoogleMapsLink gibt den klickbaren URL-Link in der Konsole aus
func GetGoogleMapsLink(latitude, longitude float64) string {
	return fmt.Sprintf("https://www.google.com/maps?q=%f,%f", latitude, longitude)
}

func GetGoogleEarthLink(latitude, longitude float64) string {
	return fmt.Sprintf("https://earth.google.com/web/search/%.8f,%.8f", latitude, longitude)
}

func TestGPSRead(r io.Reader) error {
	buf := make([]byte, 1024)
	var str strings.Builder
	str.Grow(1024)

	reader := bufio.NewReader(r)
	reader.Reset(r)
	time.Sleep(150 * time.Millisecond)

	deadline := time.Now().Add(1200 * time.Millisecond)

	for time.Now().Before(deadline) {
		n, err := reader.Read(buf)
		if err != nil {
			return err
		}
		if n > 0 {
			str.Write(buf[:n])
			chunk := str.String()
			if (strings.Contains(chunk, "$G") || strings.Contains(chunk, "$P")) && strings.Contains(chunk, "*") {
				return nil
			}
		}
	}
	// 	log.Printf("Nix - %s", str.String())
	return fmt.Errorf("no valid data")
}
