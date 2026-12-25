package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/swarm"
	"github.com/moby/moby/api/types/system"
	"github.com/moby/moby/client"
)

type mockInfoClient struct {
	result client.SystemInfoResult
	err    error
}

func (m *mockInfoClient) Info(context.Context, client.InfoOptions) (client.SystemInfoResult, error) {
	return m.result, m.err
}

func TestHasLabel(t *testing.T) {
	tests := []struct {
		name          string
		labels        map[string]string
		key           string
		value         string
		matchBehavior MatchBehavior
		separator     string
		expected      bool
	}{
		{
			"match exact",
			map[string]string{"docker-volume-backup.stop-during-backup": "service1"},
			"docker-volume-backup.stop-during-backup",
			"service1",
			"match",
			",",
			true,
		},
		{
			"match mismatch",
			map[string]string{"docker-volume-backup.stop-during-backup": "service2"},
			"docker-volume-backup.stop-during-backup",
			"service1",
			"match",
			",",
			false,
		},
		{
			"match does not split",
			map[string]string{"docker-volume-backup.stop-during-backup": "service1,service2"},
			"docker-volume-backup.stop-during-backup",
			"service1",
			"match",
			",",
			false,
		},
		{
			"one-of first",
			map[string]string{"docker-volume-backup.stop-during-backup": "service1,service2"},
			"docker-volume-backup.stop-during-backup",
			"service1",
			"one-of",
			",",
			true,
		},
		{
			"one-of last with spaces",
			map[string]string{"docker-volume-backup.stop-during-backup": "service1, service2"},
			"docker-volume-backup.stop-during-backup",
			"service2",
			"one-of",
			",",
			true,
		},
		{
			"one-of no member",
			map[string]string{"docker-volume-backup.stop-during-backup": "service1,service2"},
			"docker-volume-backup.stop-during-backup",
			"service3",
			"one-of",
			",",
			false,
		},
		{
			"one-of single value",
			map[string]string{"docker-volume-backup.stop-during-backup": "true"},
			"docker-volume-backup.stop-during-backup",
			"true",
			"one-of",
			",",
			true,
		},
		{
			"one-of custom separator",
			map[string]string{"docker-volume-backup.stop-during-backup": "a,b|c,d"},
			"docker-volume-backup.stop-during-backup",
			"c,d",
			"one-of",
			"|",
			true,
		},
		{
			"one-of empty separator explodes string",
			map[string]string{"docker-volume-backup.stop-during-backup": "abc"},
			"docker-volume-backup.stop-during-backup",
			"b",
			"one-of",
			"",
			true,
		},
		{
			"label absent",
			map[string]string{},
			"docker-volume-backup.stop-during-backup",
			"true",
			"one-of",
			",",
			false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result := hasLabel(test.labels, test.key, test.value, test.matchBehavior, test.separator)
			if result != test.expected {
				t.Errorf("Expected %v, got %v", test.expected, result)
			}
		})
	}
}

func TestIsSwarm(t *testing.T) {
	tests := []struct {
		name        string
		client      *mockInfoClient
		expected    bool
		expectError bool
	}{
		{
			"swarm",
			&mockInfoClient{
				result: client.SystemInfoResult{
					Info: system.Info{
						Swarm: swarm.Info{
							LocalNodeState:   swarm.LocalNodeStateActive,
							ControlAvailable: true,
						},
					},
				},
			},
			true,
			false,
		},
		{
			"worker",
			&mockInfoClient{
				result: client.SystemInfoResult{
					Info: system.Info{
						Swarm: swarm.Info{
							LocalNodeState: swarm.LocalNodeStateActive,
						},
					},
				},
			},
			false,
			false,
		},
		{
			"compose",
			&mockInfoClient{
				result: client.SystemInfoResult{
					Info: system.Info{
						Swarm: swarm.Info{
							LocalNodeState: swarm.LocalNodeStateInactive,
						},
					},
				},
			},
			false,
			false,
		},
		{
			"balena",
			&mockInfoClient{
				result: client.SystemInfoResult{
					Info: system.Info{
						Swarm: swarm.Info{
							LocalNodeState: "",
						},
					},
				},
			},
			false,
			false,
		},
		{
			"error",
			&mockInfoClient{
				err: errors.New("the dinosaurs escaped"),
			},
			false,
			true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result, err := isSwarm(test.client)
			if (err != nil) != test.expectError {
				t.Errorf("Unexpected error value %v", err)
			}
			if test.expected != result {
				t.Errorf("Expected %v, got %v", test.expected, result)
			}
		})
	}
}

func TestRestartReportsScaleUpError(t *testing.T) {
	replicas := uint64(1)
	service := swarm.Service{
		ID: "test-service",
		Spec: swarm.ServiceSpec{
			Annotations: swarm.Annotations{
				Labels: map[string]string{"docker-volume-backup.stop-during-backup": "true"},
			},
			Mode: swarm.ServiceMode{Replicated: &swarm.ReplicatedService{Replicas: &replicas}},
			// keeps the progress check from waiting for the default 5s
			UpdateConfig: &swarm.UpdateConfig{Monitor: time.Nanosecond},
		},
	}

	// a minimal Docker API that accepts the scale down and rejects the scale up
	updates := 0
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var response any = []any{}
		switch {
		case strings.HasSuffix(r.URL.Path, "/_ping"):
			w.Header().Set("Api-Version", client.MaxAPIVersion)
		case strings.HasSuffix(r.URL.Path, "/info"):
			response = system.Info{Swarm: swarm.Info{LocalNodeState: swarm.LocalNodeStateActive, ControlAvailable: true}}
		case strings.HasSuffix(r.URL.Path, "/services"):
			response = []swarm.Service{service}
		case strings.HasSuffix(r.URL.Path, "/services/test-service"):
			response = service
		case strings.HasSuffix(r.URL.Path, "/services/test-service/update"):
			updates++
			response = swarm.ServiceUpdateResponse{}
			if updates > 1 {
				w.WriteHeader(http.StatusInternalServerError)
				response = map[string]string{"message": "update out of sequence"}
			}
			var spec swarm.ServiceSpec
			if err := json.NewDecoder(r.Body).Decode(&spec); err == nil {
				service.Spec = spec
			}
		}
		_ = json.NewEncoder(w).Encode(response)
	}))
	defer api.Close()

	cli, err := client.New(client.WithHost("tcp://" + api.Listener.Addr().String()))
	if err != nil {
		t.Fatalf("Unexpected error %v", err)
	}
	s := &script{
		cli:    cli,
		c:      &Config{BackupStopDuringBackupLabel: "true", BackupStopDuringBackupNoRestartLabel: "true", BackupStopServiceTimeout: time.Minute},
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		stats:  &Stats{},
	}

	restart, err := s.stopContainersAndServices()
	if err != nil {
		t.Fatalf("Unexpected error scaling down %v", err)
	}
	if err := restart(); err == nil || !strings.Contains(err.Error(), "update out of sequence") {
		t.Errorf("Expected the scale up error to be returned, got %v", err)
	}
}
