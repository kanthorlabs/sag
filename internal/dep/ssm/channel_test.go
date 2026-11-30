package ssm_test

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	awsssm "github.com/aws/aws-sdk-go-v2/service/ssm"
	"go.uber.org/goleak"

	"github.com/kanthorlabs/sag/internal/dep/ssm"
	"github.com/kanthorlabs/sag/internal/dep/ssm/ssmfake"
)

type fakeStarter struct {
	url   string
	token string
}

func (f *fakeStarter) StartSession(_ context.Context, _ *awsssm.StartSessionInput, _ ...func(*awsssm.Options)) (*awsssm.StartSessionOutput, error) {
	return &awsssm.StartSessionOutput{
		StreamUrl:  &f.url,
		TokenValue: &f.token,
	}, nil
}

func wsURL(httpURL string) string {
	return "ws" + strings.TrimPrefix(httpURL, "http")
}

func dialAgent(t *testing.T, agent *ssmfake.Agent, srvURL string, opts ...ssm.DialerOption) net.Conn {
	t.Helper()
	starter := &fakeStarter{url: wsURL(srvURL), token: "test-token"}
	d := ssm.NewDialer(starter, "i-test", "", nil, opts...)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := d.DialContext(ctx, "tcp", "db.example.com:5432")
	if err != nil {
		t.Fatalf("DialContext: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

func newAgentServer(t *testing.T, cfg ssmfake.AgentConfig) (*ssmfake.Agent, string) {
	t.Helper()
	agent := ssmfake.NewAgent(cfg)
	srv := agent.Start()
	t.Cleanup(srv.Close)
	return agent, srv.URL
}

func TestSSMChannelTextFrame(t *testing.T) {
	agent, srvURL := newAgentServer(t, ssmfake.AgentConfig{})
	conn := dialAgent(t, agent, srvURL)
	_ = conn

	if !agent.FirstMsgIsText() {
		t.Error("first WebSocket message was not a text frame")
	}
}

func TestSSMChannelOpenDataChannelFields(t *testing.T) {
	agent, srvURL := newAgentServer(t, ssmfake.AgentConfig{})
	conn := dialAgent(t, agent, srvURL)
	_ = conn

	open := agent.OpenInput()
	if open == nil {
		t.Fatal("OpenInput is nil")
	}
	if open.TokenValue == "" {
		t.Error("TokenValue is empty")
	}
	if open.ClientId == "" {
		t.Error("ClientId is empty")
	}
	if open.ClientVersion == "" {
		t.Error("ClientVersion is empty")
	}
}

func TestSSMChannelHandshakeResponseActionStatusInt(t *testing.T) {
	agent, srvURL := newAgentServer(t, ssmfake.AgentConfig{HandshakeAction: "SessionType"})
	conn := dialAgent(t, agent, srvURL)
	_ = conn

	resp := agent.HandshakeRespReceived()
	if resp == nil {
		t.Fatal("HandshakeResponse is nil")
	}
	if len(resp.ProcessedClientActions) == 0 {
		t.Fatal("ProcessedClientActions is empty")
	}
	for _, a := range resp.ProcessedClientActions {
		if a.ActionType == "SessionType" && a.ActionStatus != 1 {
			t.Errorf("SessionType ActionStatus: got %d want 1", a.ActionStatus)
		}
	}
}

func TestSSMChannelAckBeforeData(t *testing.T) {
	agent, srvURL := newAgentServer(t, ssmfake.AgentConfig{})
	starter := &fakeStarter{url: wsURL(srvURL), token: "tok"}
	d := ssm.NewDialer(starter, "i-test", "", nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	done := make(chan net.Conn, 1)
	go func() {
		conn, err := d.DialContext(ctx, "tcp", "h:1234")
		if err != nil {
			done <- nil
			return
		}
		done <- conn
	}()

	acked := agent.WaitForAck(3 * time.Second)
	if !acked {
		t.Fatal("did not receive ack for handshake_complete within 3s")
	}

	select {
	case conn := <-done:
		if conn != nil {
			conn.Close()
		}
	case <-time.After(2 * time.Second):
		t.Fatal("DialContext did not return within 2s after ack")
	}
}

func TestSSMChannelTerminateSessionCausesEOF(t *testing.T) {
	agent, srvURL := newAgentServer(t, ssmfake.AgentConfig{})
	conn := dialAgent(t, agent, srvURL)

	if !agent.WaitForConn(2 * time.Second) {
		t.Fatal("agent did not get connection")
	}

	_ = agent.SendFlag(context.Background(), ssmfake.FlagTerminateSession)

	buf := make([]byte, 10)
	conn.SetDeadline(time.Now().Add(3 * time.Second))
	_, err := conn.Read(buf)
	if err != io.EOF {
		t.Errorf("expected io.EOF, got %v", err)
	}
}

func TestFlagDisconnectToPort(t *testing.T) {
	agent, srvURL := newAgentServer(t, ssmfake.AgentConfig{})
	conn := dialAgent(t, agent, srvURL)

	if !agent.WaitForConn(2 * time.Second) {
		t.Fatal("agent did not get connection")
	}

	_ = agent.SendFlag(context.Background(), ssmfake.FlagDisconnectToPort)

	buf := make([]byte, 10)
	conn.SetDeadline(time.Now().Add(3 * time.Second))
	_, err := conn.Read(buf)
	if err != io.EOF {
		t.Errorf("expected io.EOF, got %v", err)
	}
}

func TestFlagConnectToPortError(t *testing.T) {
	agent, srvURL := newAgentServer(t, ssmfake.AgentConfig{})
	conn := dialAgent(t, agent, srvURL)

	if !agent.WaitForConn(2 * time.Second) {
		t.Fatal("agent did not get connection")
	}

	_ = agent.SendFlag(context.Background(), ssmfake.FlagConnectToPortError)

	buf := make([]byte, 10)
	conn.SetDeadline(time.Now().Add(3 * time.Second))
	_, err := conn.Read(buf)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	want := "aws ssm: agent could not connect to remote host db.example.com:5432"
	if err.Error() != want {
		t.Errorf("error: got %q want %q", err.Error(), want)
	}
}

func TestAckFields(t *testing.T) {
	var sentID [16]byte
	for i := range sentID {
		sentID[i] = byte(i)
	}

	agent, srvURL := newAgentServer(t, ssmfake.AgentConfig{})
	conn := dialAgent(t, agent, srvURL)

	if !agent.WaitForConn(2 * time.Second) {
		t.Fatal("agent did not get connection")
	}

	_ = agent.SendOutputWithID(context.Background(), 42, 0, sentID, []byte("hello"))

	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 10)
	_, _ = conn.Read(buf)

	time.Sleep(100 * time.Millisecond)

	type ackContent struct {
		AcknowledgedMessageId             string `json:"AcknowledgedMessageId"`
		AcknowledgedMessageSequenceNumber int64  `json:"AcknowledgedMessageSequenceNumber"`
	}
	received := agent.Received()
	var ackMsg *ssmfake.Message
	var ac ackContent
	for i := range received {
		if received[i].MessageType != "acknowledge" {
			continue
		}
		var c ackContent
		if err := json.Unmarshal(received[i].Payload, &c); err != nil {
			t.Fatalf("parse ack payload: %v", err)
		}
		if c.AcknowledgedMessageSequenceNumber == 42 {
			ackMsg = &received[i]
			ac = c
			break
		}
	}
	if ackMsg == nil {
		t.Fatal("no ack for sequence 42 received by agent")
	}

	wantID := "00010203-0405-0607-0809-0a0b0c0d0e0f"
	if ac.AcknowledgedMessageId != wantID {
		t.Errorf("AcknowledgedMessageId: got %q want %q", ac.AcknowledgedMessageId, wantID)
	}
	if ackMsg.Flags != 3 {
		t.Errorf("ack Flags: got %d want 3", ackMsg.Flags)
	}
}

func TestRetransmission(t *testing.T) {
	agent, srvURL := newAgentServer(t, ssmfake.AgentConfig{
		SkipDataAck: true,
	})
	conn := dialAgent(t, agent, srvURL, ssm.WithRetxInterval(50*time.Millisecond))

	if !agent.WaitForConn(2 * time.Second) {
		t.Fatal("agent did not get connection")
	}

	_, err := conn.Write([]byte("test payload"))
	if err != nil {
		t.Fatalf("Write: %v", err)
	}

	time.Sleep(300 * time.Millisecond)

	received := agent.Received()
	inputMsgs := filterByType(received, "input_stream_data")
	if len(inputMsgs) < 2 {
		t.Fatalf("expected retransmission, got %d input_stream_data messages", len(inputMsgs))
	}
	if string(inputMsgs[0].Payload) != "test payload" {
		t.Errorf("retransmitted payload mismatch")
	}
	if inputMsgs[0].SequenceNumber != inputMsgs[1].SequenceNumber {
		t.Errorf("retransmit sequence number changed")
	}

	if err := agent.SendAck(context.Background(), inputMsgs[0]); err != nil {
		t.Fatalf("SendAck: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	countAtAck := len(filterByType(agent.Received(), "input_stream_data"))

	time.Sleep(300 * time.Millisecond)
	countAfter := len(filterByType(agent.Received(), "input_stream_data"))

	if countAfter > countAtAck+1 {
		t.Errorf("retransmission should have stopped after ack: %d extra messages", countAfter-countAtAck)
	}
}

func TestOrderedDelivery(t *testing.T) {
	agent, srvURL := newAgentServer(t, ssmfake.AgentConfig{})
	conn := dialAgent(t, agent, srvURL)

	if !agent.WaitForConn(2 * time.Second) {
		t.Fatal("agent did not get connection")
	}

	var id2, id0, id1 [16]byte
	id0[0] = 0xa0
	id1[0] = 0xa1
	id2[0] = 0xa2

	ctx := context.Background()
	first := ssmfake.FirstDataSequenceNumber
	_ = agent.SendOutputWithID(ctx, first+2, 0, id2, []byte("two"))
	_ = agent.SendOutputWithID(ctx, first, 0, id0, []byte("zero"))
	_ = agent.SendOutputWithID(ctx, first+1, 0, id1, []byte("one"))

	conn.SetDeadline(time.Now().Add(3 * time.Second))

	var got []string
	buf := make([]byte, 10)
	for i := 0; i < 3; i++ {
		n, err := conn.Read(buf)
		if err != nil {
			t.Fatalf("Read %d: %v", i, err)
		}
		got = append(got, string(buf[:n]))
	}

	want := []string{"zero", "one", "two"}
	for i, w := range want {
		if got[i] != w {
			t.Errorf("order[%d]: got %q want %q", i, got[i], w)
		}
	}
}

func TestPauseStartPublication(t *testing.T) {
	agent, srvURL := newAgentServer(t, ssmfake.AgentConfig{})
	conn := dialAgent(t, agent, srvURL)

	if !agent.WaitForConn(2 * time.Second) {
		t.Fatal("agent did not get connection")
	}

	ctx := context.Background()
	_ = agent.SendPause(ctx)
	time.Sleep(100 * time.Millisecond)

	writeDone := make(chan struct{})
	go func() {
		conn.SetWriteDeadline(time.Time{})
		_, _ = conn.Write([]byte("after pause"))
		close(writeDone)
	}()

	select {
	case <-writeDone:
		t.Error("Write returned immediately while paused")
	case <-time.After(200 * time.Millisecond):
	}

	_ = agent.SendStart(ctx)

	select {
	case <-writeDone:
	case <-time.After(2 * time.Second):
		t.Error("Write did not return after start_publication")
	}
}

func TestPingKeepalive(t *testing.T) {
	agent, srvURL := newAgentServer(t, ssmfake.AgentConfig{})
	notify := make(chan struct{}, 100)
	conn := dialAgent(t, agent, srvURL, ssm.WithPingInterval(50*time.Millisecond), ssm.WithPingNotify(notify))

	if !agent.WaitForConn(2 * time.Second) {
		t.Fatal("agent not ready")
	}

	time.Sleep(300 * time.Millisecond)

	if len(notify) == 0 {
		t.Error("no ping completed within 300ms with 50ms interval")
	}

	conn.Close()
	time.Sleep(100 * time.Millisecond)
	prev := len(notify)
	time.Sleep(150 * time.Millisecond)
	if len(notify) > prev {
		t.Error("ping sent after Close")
	}
}

func TestConcurrentSafety(t *testing.T) {
	agent, srvURL := newAgentServer(t, ssmfake.AgentConfig{
		OnData: func(p []byte) []byte { return p },
	})
	conn := dialAgent(t, agent, srvURL)

	var wg sync.WaitGroup
	deadline := time.Now().Add(2 * time.Second)

	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			buf := make([]byte, 32)
			for time.Now().Before(deadline) {
				conn.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
				_, _ = conn.Read(buf)
			}
		}()
	}
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for time.Now().Before(deadline) {
				conn.SetWriteDeadline(time.Now().Add(50 * time.Millisecond))
				_, _ = conn.Write([]byte("ping"))
				time.Sleep(5 * time.Millisecond)
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		time.Sleep(1500 * time.Millisecond)
		conn.Close()
	}()

	wg.Wait()
}

func TestEchoThroughDialContext(t *testing.T) {
	defer goleak.VerifyNone(t)

	agent := ssmfake.NewAgent(ssmfake.AgentConfig{
		OnData: func(p []byte) []byte { return p },
	})
	srv := agent.Start()
	defer srv.Close()

	starter := &fakeStarter{url: wsURL(srv.URL), token: "test-token"}
	d := ssm.NewDialer(starter, "i-test", "", nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := d.DialContext(ctx, "tcp", "db.example.com:5432")
	if err != nil {
		t.Fatalf("DialContext: %v", err)
	}
	defer conn.Close()

	msg := make([]byte, 32)
	for i := range msg {
		msg[i] = byte(i)
	}

	conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Write(msg); err != nil {
		t.Fatalf("Write: %v", err)
	}

	got := make([]byte, 32)
	if _, err := io.ReadFull(conn, got); err != nil {
		t.Fatalf("ReadFull: %v", err)
	}

	for i, b := range msg {
		if got[i] != b {
			t.Errorf("byte[%d]: got %02x want %02x", i, got[i], b)
		}
	}
}

func TestTerminateSessionOnClose(t *testing.T) {
	agent, srvURL := newAgentServer(t, ssmfake.AgentConfig{
		AgentVersion: "3.2.0.0",
	})
	conn := dialAgent(t, agent, srvURL)

	if !agent.WaitForConn(2 * time.Second) {
		t.Fatal("agent not ready")
	}

	conn.Close()
	time.Sleep(300 * time.Millisecond)

	received := agent.Received()
	flagMsgs := filterByPayloadType(received, 10)
	if len(flagMsgs) == 0 {
		t.Fatal("no flag message received by agent")
	}
	last := flagMsgs[len(flagMsgs)-1]
	if len(last.Payload) < 4 {
		t.Fatal("flag payload too short")
	}
	val := binary.BigEndian.Uint32(last.Payload)
	if val != 2 {
		t.Errorf("TerminateSession flag value: got %d want 2", val)
	}
	if last.PayloadType != 10 {
		t.Errorf("PayloadType: got %d want 10", last.PayloadType)
	}
	if last.MessageType != "input_stream_data" {
		t.Errorf("MessageType: got %q want %q", last.MessageType, "input_stream_data")
	}
}

func TestZeroLengthWrite(t *testing.T) {
	agent, srvURL := newAgentServer(t, ssmfake.AgentConfig{})
	conn := dialAgent(t, agent, srvURL)

	if !agent.WaitForConn(2 * time.Second) {
		t.Fatal("agent did not get connection")
	}

	countBefore := len(filterByType(agent.Received(), "input_stream_data"))

	n, err := conn.Write([]byte{})
	if err != nil {
		t.Errorf("zero-length Write returned error: %v", err)
	}
	if n != 0 {
		t.Errorf("zero-length Write returned n=%d", n)
	}

	time.Sleep(100 * time.Millisecond)
	countAfter := len(filterByType(agent.Received(), "input_stream_data"))
	if countAfter != countBefore {
		t.Errorf("zero-length Write sent %d frame(s)", countAfter-countBefore)
	}
}

func filterByType(msgs []ssmfake.Message, msgType string) []ssmfake.Message {
	var out []ssmfake.Message
	for _, m := range msgs {
		if m.MessageType == msgType {
			out = append(out, m)
		}
	}
	return out
}

func filterByPayloadType(msgs []ssmfake.Message, pt uint32) []ssmfake.Message {
	var out []ssmfake.Message
	for _, m := range msgs {
		if m.PayloadType == pt {
			out = append(out, m)
		}
	}
	return out
}

func TestClientVersionSelectsBasicPortForwarding(t *testing.T) {
	agent, srvURL := newAgentServer(t, ssmfake.AgentConfig{})
	dialAgent(t, agent, srvURL)

	resp := agent.HandshakeRespReceived()
	if resp == nil {
		t.Fatal("no handshake_response received")
	}
	if ssmfake.SelectsMuxPortForwarding(resp.ClientVersion) {
		t.Errorf("handshake ClientVersion %q selects mux port forwarding; want basic", resp.ClientVersion)
	}
	if v := agent.OpenInput().ClientVersion; ssmfake.SelectsMuxPortForwarding(v) {
		t.Errorf("open_data_channel ClientVersion %q selects mux port forwarding; want basic", v)
	}
}

func TestEachMessageHasUniqueMessageID(t *testing.T) {
	agent, srvURL := newAgentServer(t, ssmfake.AgentConfig{})
	conn := dialAgent(t, agent, srvURL)
	for _, p := range []string{"one", "two", "three"} {
		if _, err := conn.Write([]byte(p)); err != nil {
			t.Fatalf("Write: %v", err)
		}
	}

	deadline := time.Now().Add(2 * time.Second)
	var data []ssmfake.Message
	for time.Now().Before(deadline) {
		data = data[:0]
		for _, m := range agent.Received() {
			if m.MessageType == "input_stream_data" {
				data = append(data, m)
			}
		}
		if len(data) >= 3 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(data) < 3 {
		t.Fatalf("agent received %d data messages; want 3", len(data))
	}
	seen := map[[16]byte]bool{}
	for _, m := range data {
		if m.MessageID == ([16]byte{}) {
			t.Fatalf("message %d has a zero MessageId", m.SequenceNumber)
		}
		if seen[m.MessageID] {
			t.Fatalf("message %d repeats a MessageId", m.SequenceNumber)
		}
		seen[m.MessageID] = true
	}
}

func TestClientIDIsUUID(t *testing.T) {
	agent, srvURL := newAgentServer(t, ssmfake.AgentConfig{})
	dialAgent(t, agent, srvURL)
	id := agent.OpenInput().ClientId
	if len(id) != 36 || strings.Count(id, "-") != 4 || id[14] != '4' {
		t.Fatalf("ClientId %q is not a version 4 UUID", id)
	}
}

func TestTerminateFlagTakesNextSequenceNumber(t *testing.T) {
	agent, srvURL := newAgentServer(t, ssmfake.AgentConfig{})
	conn := dialAgent(t, agent, srvURL)
	if _, err := conn.Write([]byte("data")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	conn.Close()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		var dataSeq, flagSeq int64 = -1, -1
		for _, m := range agent.Received() {
			if m.MessageType != "input_stream_data" {
				continue
			}
			switch m.PayloadType {
			case 1:
				dataSeq = m.SequenceNumber
			case 10:
				flagSeq = m.SequenceNumber
			}
		}
		if flagSeq >= 0 {
			if flagSeq != dataSeq+1 {
				t.Fatalf("flag sequence %d; want %d after data sequence %d", flagSeq, dataSeq+1, dataSeq)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("agent received no flag message")
}
