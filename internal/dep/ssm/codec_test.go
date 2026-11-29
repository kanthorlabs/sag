package ssm

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
)

type goldenFile struct {
	Source          string        `json:"source"`
	CommitHash      string        `json:"commit_hash"`
	ClientMessages  []goldenMsg   `json:"client_messages"`
	NegativeVectors []negativeVec `json:"negative_vectors"`
}

type goldenMsg struct {
	Description    string `json:"description"`
	MessageType    string `json:"message_type"`
	SequenceNumber int64  `json:"sequence_number"`
	Flags          uint64 `json:"flags"`
	MessageIDHex   string `json:"message_id_hex"`
	PayloadType    uint32 `json:"payload_type"`
	PayloadHex     string `json:"payload_hex"`
	WireHex        string `json:"wire_hex"`
	DecodeOnly     bool   `json:"decode_only"`
}

type negativeVec struct {
	Description   string `json:"description"`
	WireHex       string `json:"wire_hex"`
	ExpectedError string `json:"expected_error"`
}

func loadGolden(t *testing.T) goldenFile {
	t.Helper()
	data, err := os.ReadFile("testdata/golden.json")
	if err != nil {
		t.Fatalf("read golden.json: %v", err)
	}
	var g goldenFile
	if err := json.Unmarshal(data, &g); err != nil {
		t.Fatalf("parse golden.json: %v", err)
	}
	return g
}

func mustDecodeHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("decode hex %q: %v", s, err)
	}
	return b
}

func TestCodecGoldenVectors(t *testing.T) {
	g := loadGolden(t)

	for _, v := range g.ClientMessages {
		v := v
		t.Run(v.Description, func(t *testing.T) {
			wire := mustDecodeHex(t, v.WireHex)
			payload := mustDecodeHex(t, v.PayloadHex)
			msgIDBytes := mustDecodeHex(t, v.MessageIDHex)

			msg, err := decodeMsg(wire)
			if err != nil {
				t.Fatalf("decodeMsg: %v", err)
			}

			if msg.MessageType != v.MessageType {
				t.Errorf("MessageType: got %q want %q", msg.MessageType, v.MessageType)
			}
			if msg.SequenceNumber != v.SequenceNumber {
				t.Errorf("SequenceNumber: got %d want %d", msg.SequenceNumber, v.SequenceNumber)
			}
			if msg.Flags != v.Flags {
				t.Errorf("Flags: got %d want %d", msg.Flags, v.Flags)
			}
			if msg.PayloadType != v.PayloadType {
				t.Errorf("PayloadType: got %d want %d", msg.PayloadType, v.PayloadType)
			}

			var wantID [16]byte
			copy(wantID[:], msgIDBytes)
			if msg.MessageID != wantID {
				t.Errorf("MessageID: got %x want %x", msg.MessageID, wantID)
			}

			if string(msg.Payload) != string(payload) {
				t.Errorf("Payload mismatch: got %x want %x", msg.Payload, payload)
			}

			if len(payload) > 0 {
				digest := sha256.Sum256(payload)
				if digest != msg.PayloadDigest {
					t.Errorf("PayloadDigest mismatch for %q", v.Description)
				}
			}

			if !v.DecodeOnly {
				encoded := encodeMsg(msg)
				if string(encoded) != string(wire) {
					t.Errorf("re-encode mismatch for %q\ngot  %x\nwant %x", v.Description, encoded, wire)
				}
			}
		})
	}
}

func TestCodecNegativeVectors(t *testing.T) {
	g := loadGolden(t)

	for _, v := range g.NegativeVectors {
		v := v
		t.Run(v.Description, func(t *testing.T) {
			wire := mustDecodeHex(t, v.WireHex)
			_, err := decodeMsg(wire)
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", v.ExpectedError)
			}
		})
	}
}

func TestUUIDHalfSwap(t *testing.T) {
	var input [16]byte
	for i := range input {
		input[i] = byte(i)
	}

	encoded := encodeMsg(agentMsg{
		MessageType: msgTypeInputStreamData,
		PayloadType: payloadTypeOutput,
		MessageID:   input,
		CreatedDate: 1700000000000,
	})

	msg, err := decodeMsg(encoded)
	if err != nil {
		t.Fatalf("decodeMsg: %v", err)
	}

	if msg.MessageID != input {
		t.Errorf("UUID round-trip failed: got %x want %x", msg.MessageID, input)
	}

	wid := uuidWireEncode(input)
	for i, b := range input[8:16] {
		if wid[i] != b {
			t.Errorf("wire[%d]=%02x want input[8+%d]=%02x", i, wid[i], i, b)
		}
	}
	for i, b := range input[0:8] {
		if wid[8+i] != b {
			t.Errorf("wire[%d]=%02x want input[%d]=%02x", 8+i, wid[8+i], i, b)
		}
	}
}

func TestDigestValidation(t *testing.T) {
	msg := agentMsg{
		MessageType: msgTypeOutputStreamData,
		PayloadType: payloadTypeOutput,
		Payload:     []byte("correct payload"),
		CreatedDate: 1700000000000,
	}
	wire := encodeMsg(msg)

	wire[80] ^= 0xff

	_, err := decodeMsg(wire)
	if err == nil {
		t.Fatal("expected digest error, got nil")
	}
}

func TestUUIDStringFormat(t *testing.T) {
	var id [16]byte
	for i := range id {
		id[i] = byte(i)
	}
	s := uuidString(id)
	want := "00010203-0405-0607-0809-0a0b0c0d0e0f"
	if s != want {
		t.Errorf("uuidString: got %q want %q", s, want)
	}
}
