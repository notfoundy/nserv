package metrics

import (
	"bytes"
	"context"
	"errors"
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

// query times an answer of the game.
func query(ctx context.Context, port int) float64 {
	start := time.Now()
	if _, err := steamInfo(ctx, port); err != nil {
		return Failed
	}
	return milliseconds(start)
}

var errAnswer = errors.New("unexpected answer to the Steam query")

// SteamPlayers returns the number of players of a game, and how many it accepts.
func SteamPlayers(ctx context.Context, port int) (players, limit int, err error) {
	info, err := steamInfo(ctx, port)
	if err != nil {
		return 0, 0, err
	}
	// The version of the protocol, then 4 texts that end with a zero: name, map, folder and game.
	if len(info) == 0 {
		return 0, 0, errAnswer
	}
	info = info[1:]
	for range 4 {
		var ok bool
		if _, info, ok = bytes.Cut(info, []byte{0}); !ok {
			return 0, 0, errAnswer
		}
	}
	// The ID of the game takes 2 bytes.
	if len(info) < 4 {
		return 0, 0, errAnswer
	}
	return int(info[2]), int(info[3]), nil
}

// steamInfo sends an A2S_INFO request, the one of the Steam server browser, and returns what follows the
// header of the answer. See https://developer.valvesoftware.com/wiki/Server_queries
func steamInfo(ctx context.Context, port int) ([]byte, error) {
	conn, err := (&net.Dialer{}).DialContext(ctx, "udp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(probeTimeout))

	request, answer := queryRequest, make([]byte, 2048)
	// The server first asks to send the request again with a number of its choice.
	for range 3 {
		if _, err := conn.Write(request); err != nil {
			return nil, err
		}
		n, err := conn.Read(answer)
		if err != nil {
			return nil, err
		}
		if n < 5 || !bytes.HasPrefix(answer, queryHeader) {
			return nil, errAnswer
		}
		switch {
		case answer[4] == 'I':
			return answer[5:n], nil
		case answer[4] == 'A' && n >= 9:
			request = append(bytes.Clone(queryRequest), answer[5:9]...)
		default:
			return nil, errAnswer
		}
	}
	return nil, errAnswer
}
