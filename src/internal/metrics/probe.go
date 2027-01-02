package metrics

import (
	"bytes"
	"context"
	"net"
	"strconv"
	"time"
)

// Shorter than Interval, so that a probe never delays the next sample.
const probeTimeout = 2 * time.Second

func milliseconds(since time.Time) float64 { return float64(time.Since(since).Microseconds()) / 1000 }

// ping times a TCP connection, which takes one round trip: a real ping needs more rights.
func ping(ctx context.Context, address string) float64 {
	start := time.Now()
	conn, err := (&net.Dialer{Timeout: probeTimeout}).DialContext(ctx, "tcp", address)
	if err != nil {
		return Failed
	}
	defer conn.Close()
	return milliseconds(start)
}

var (
	queryHeader  = []byte("\xff\xff\xff\xff")
	queryRequest = []byte("\xff\xff\xff\xffTSource Engine Query\x00")
)

// query times an A2S_INFO request, the one of the Steam server browser.
// See https://developer.valvesoftware.com/wiki/Server_queries
func query(ctx context.Context, port int) float64 {
	start := time.Now()
	conn, err := (&net.Dialer{}).DialContext(ctx, "udp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return Failed
	}
	defer conn.Close()
	conn.SetDeadline(start.Add(probeTimeout))

	request, answer := queryRequest, make([]byte, 2048)
	// The server first asks to send the request again with a number of its choice.
	for range 3 {
		if _, err := conn.Write(request); err != nil {
			return Failed
		}
		n, err := conn.Read(answer)
		if err != nil || n < 5 || !bytes.HasPrefix(answer, queryHeader) {
			return Failed
		}
		switch {
		case answer[4] == 'I':
			return milliseconds(start)
		case answer[4] == 'A' && n >= 9:
			request = append(bytes.Clone(queryRequest), answer[5:9]...)
		default:
			return Failed
		}
	}
	return Failed
}
