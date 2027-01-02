package games

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"nserv/internal/nserv"
)

// Each refusal is a failed login for the server.
const refusedFor = 10 * time.Minute

var errRefused = errors.New("the game refuses SERVERADMINPASSWORD: was the admin password changed in-game?")

// satisfactory reads the HTTPS API of the server, on the port of the game.
type satisfactory struct {
	url    string
	client *http.Client
	now    func() time.Time

	token     string
	refused   string // the last password that was refused
	refusedAt time.Time
}

func newSatisfactory() *satisfactory {
	return &satisfactory{
		url: "https://127.0.0.1:7777/api/v1",
		now: time.Now,
		client: &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
			// The server makes its own certificate, and the request does not leave the machine.
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
			IdleConnTimeout: time.Minute,
		}},
	}
}

type satisfactoryAnswer struct {
	ErrorCode string
	Data      struct {
		AuthenticationToken string
		ServerGameState     *struct {
			NumConnectedPlayers *int
			PlayerLimit         *int
			TechTier            int
			AverageTickRate     float64
		}
	}
}

func (s *satisfactory) ask(ctx context.Context, function string, data any) (answer satisfactoryAnswer, err error) {
	body, err := json.Marshal(map[string]any{"function": function, "data": data})
	if err != nil {
		return answer, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url, bytes.NewReader(body))
	if err != nil {
		return answer, err
	}
	request.Header.Set("Content-Type", "application/json")
	if s.token != "" {
		request.Header.Set("Authorization", "Bearer "+s.token)
	}
	response, err := s.client.Do(request)
	if err != nil {
		return answer, err
	}
	defer response.Body.Close()
	content, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return answer, err
	}
	// The errors are in the answer too, but a refused token may come without any.
	if err := json.Unmarshal(content, &answer); err != nil && response.StatusCode == http.StatusOK {
		return answer, fmt.Errorf("unexpected answer of the game: %w", err)
	}
	return answer, nil
}

func (s *satisfactory) logIn(ctx context.Context, password string) error {
	if s.refused == password && s.now().Sub(s.refusedAt) < refusedFor {
		return errRefused
	}
	s.token = ""
	answer, err := s.ask(ctx, "PasswordLogin", map[string]string{
		"MinimumPrivilegeLevel": "Administrator", "Password": password,
	})
	switch {
	case err != nil:
		return err
	case answer.ErrorCode == "wrong_password":
		s.refused, s.refusedAt = password, s.now()
		return errRefused
	case answer.Data.AuthenticationToken == "":
		return fmt.Errorf("the game does not accept the login: %q", answer.ErrorCode)
	}
	s.token, s.refused = answer.Data.AuthenticationToken, ""
	return nil
}

// state returns nil if the token is missing or refused.
func (s *satisfactory) state(ctx context.Context) (*nserv.Stats, error) {
	if s.token == "" {
		return nil, nil
	}
	answer, err := s.ask(ctx, "QueryServerState", struct{}{})
	state := answer.Data.ServerGameState
	if err != nil || state == nil {
		return nil, err
	}
	return &nserv.Stats{Players: state.NumConnectedPlayers, Max: state.PlayerLimit, Extra: []nserv.Figure{{
		Title: "Factory", Value: fmt.Sprintf("Tier %d · %.0f ticks/s", state.TechTier, state.AverageTickRate),
	}}}, nil
}

func (s *satisfactory) Stats(ctx context.Context, c Container) (nserv.Stats, error) {
	// The token is kept, but the server may have forgotten it.
	stats, err := s.state(ctx)
	if err == nil && stats == nil {
		if err = s.logIn(ctx, c.Env["SERVERADMINPASSWORD"]); err == nil {
			stats, err = s.state(ctx)
		}
	}
	switch {
	case err != nil:
		return nserv.Stats{}, err
	case stats == nil:
		return nserv.Stats{}, errors.New("the game does not give its state")
	}
	return *stats, nil
}
