package main

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/spf13/cobra"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCloudExec(t *testing.T) {
	id := "12345678-1234-4567-8123-123456789abc"
	t.Setenv("SOULINK_CLOUD_TOKEN", "slc_test")
	t.Setenv("SOULINK_TOKEN", "tunnel-only")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer slc_test" || r.Method != "POST" {
			t.Error("wrong credential")
		}
		json.NewEncoder(w).Encode(kubeAccess{Server: kubeBase + id, Namespace: "sl-" + strings.ReplaceAll(id, "-", ""), Token: "slck_test", ExpiresAt: time.Now().Add(time.Minute)})
	}))
	defer srv.Close()
	for _, args := range [][]string{{"env", "kubeconfig", "demo/dev"}, {"auth", "kube-token", "--environment", id}} {
		root := &cobra.Command{Use: "soulink"}
		addCloudCommands(root, nil, srv.URL)
		var buf bytes.Buffer
		root.SetOut(&buf)
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		if !json.Valid(buf.Bytes()) || strings.Contains(buf.String(), "slc_test") || strings.Contains(buf.String(), "slck_test") != (args[0] == "auth") {
			t.Fatal("unexpected credential output")
		}
	}
	t.Setenv("SOULINK_CLOUD_TOKEN", "")
	if _, err := cloudSession(context.Background(), srv.URL, id); err == nil {
		t.Fatal("used tunnel credentials")
	}
}
