package ssm

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"time"
)

const (
	hdrBodyLen  = 116
	hdrTotalLen = 120

	msgTypeOpenDataChannel   = "open_data_channel"
	msgTypeHandshakeReq      = "handshake_request"
	msgTypeHandshakeResp     = "handshake_response"
	msgTypeHandshakeComplete = "handshake_complete"
	msgTypeInputStreamData   = "input_stream_data"
	msgTypeOutputStreamData  = "output_stream_data"
	msgTypeAcknowledge       = "acknowledge"
	msgTypeChannelClosed     = "channel_closed"
	msgTypeStartPublication  = "start_publication"
	msgTypePausePublication  = "pause_publication"

	payloadTypeOutput            uint32 = 1
	payloadTypeHandshakeRequest  uint32 = 5
	payloadTypeHandshakeResponse uint32 = 6
	payloadTypeHandshakeComplete uint32 = 7
	payloadTypeFlag              uint32 = 10

	flagDisconnectToPort   = uint32(1)
	flagTerminateSession   = uint32(2)
	flagConnectToPortError = uint32(3)

	basicPortForwardingClientVersion = "1.1.61.0"
)

type agentMsg struct {
	MessageType    string
	SchemaVersion  uint32
	CreatedDate    uint64
	SequenceNumber int64
	Flags          uint64
	MessageID      [16]byte
	PayloadDigest  [32]byte
	PayloadType    uint32
	Payload        []byte
}

func uuidWireEncode(id [16]byte) [16]byte {
	var w [16]byte
	copy(w[0:8], id[8:16])
	copy(w[8:16], id[0:8])
	return w
}

func uuidWireDecode(w [16]byte) [16]byte {
	var id [16]byte
	copy(id[0:8], w[8:16])
	copy(id[8:16], w[0:8])
	return id
}

func uuidString(id [16]byte) string {
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		id[0:4], id[4:6], id[6:8], id[8:10], id[10:16])
}

func encodeMsg(m agentMsg) []byte {
	digest := sha256.Sum256(m.Payload)
	buf := make([]byte, hdrTotalLen+len(m.Payload))

	binary.BigEndian.PutUint32(buf[0:4], hdrBodyLen)

	for i := 0; i < 32; i++ {
		buf[4+i] = ' '
	}
	copy(buf[4:], m.MessageType)

	sv := m.SchemaVersion
	if sv == 0 {
		sv = 1
	}
	binary.BigEndian.PutUint32(buf[36:40], sv)

	cd := m.CreatedDate
	if cd == 0 {
		cd = uint64(time.Now().UnixMilli())
	}
	binary.BigEndian.PutUint64(buf[40:48], cd)
	binary.BigEndian.PutUint64(buf[48:56], uint64(m.SequenceNumber))
	binary.BigEndian.PutUint64(buf[56:64], m.Flags)

	if m.MessageID == ([16]byte{}) {
		m.MessageID = newUUID()
	}
	wid := uuidWireEncode(m.MessageID)
	copy(buf[64:80], wid[:])

	copy(buf[80:112], digest[:])
	binary.BigEndian.PutUint32(buf[112:116], m.PayloadType)
	binary.BigEndian.PutUint32(buf[116:120], uint32(len(m.Payload)))
	copy(buf[120:], m.Payload)
	return buf
}

func decodeMsg(data []byte) (agentMsg, error) {
	if len(data) < hdrTotalLen {
		return agentMsg{}, fmt.Errorf("ssm: message too short: %d bytes", len(data))
	}

	hlen := binary.BigEndian.Uint32(data[0:4])
	if hlen == 0 {
		return agentMsg{}, fmt.Errorf("ssm: HeaderLength cannot be zero")
	}
	if hlen != hdrBodyLen {
		return agentMsg{}, fmt.Errorf("ssm: unexpected header length %d", hlen)
	}

	var m agentMsg
	raw := data[4:36]
	end := 32
	for end > 0 && (raw[end-1] == ' ' || raw[end-1] == 0) {
		end--
	}
	m.MessageType = string(raw[:end])

	if m.MessageType == "" {
		return agentMsg{}, fmt.Errorf("ssm: MessageType is missing")
	}

	m.SchemaVersion = binary.BigEndian.Uint32(data[36:40])
	m.CreatedDate = binary.BigEndian.Uint64(data[40:48])
	m.SequenceNumber = int64(binary.BigEndian.Uint64(data[48:56]))
	m.Flags = binary.BigEndian.Uint64(data[56:64])

	var wid [16]byte
	copy(wid[:], data[64:80])
	m.MessageID = uuidWireDecode(wid)

	copy(m.PayloadDigest[:], data[80:112])
	m.PayloadType = binary.BigEndian.Uint32(data[112:116])
	payloadLen := binary.BigEndian.Uint32(data[116:120])

	total := hdrTotalLen + int(payloadLen)
	if len(data) < total {
		return agentMsg{}, fmt.Errorf("ssm: payload truncated: want %d got %d", total, len(data))
	}
	m.Payload = make([]byte, payloadLen)
	copy(m.Payload, data[hdrTotalLen:total])

	if m.MessageType != msgTypeStartPublication && m.MessageType != msgTypePausePublication {
		if m.CreatedDate == 0 {
			return agentMsg{}, fmt.Errorf("ssm: CreatedDate is missing")
		}
		if payloadLen > 0 {
			got := sha256.Sum256(m.Payload)
			if got != m.PayloadDigest {
				return agentMsg{}, fmt.Errorf("ssm: payload Hash is not valid")
			}
		}
	}

	return m, nil
}
