package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestNamedSessionBinding(t *testing.T) {
	const id = "12345678-1234-4567-8123-123456789abc"
	personal := true
	a := kubeAccess{Workspace: "jason", Project: "personal", Environment: "default", PersonalDefault: &personal, Namespace: "u-jason"}
	if !a.matches(id, id) || !a.matches(id, "personal/default") || a.matches(id, "other/default") {
		t.Fatal("personal binding")
	}
	a.Namespace = "u-other"
	if a.matches(id, id) {
		t.Fatal("foreign namespace")
	}
	personal = false
	a.Namespace = "e-jason-personal-default"
	if !a.matches(id, id) {
		t.Fatal("project binding")
	}
	a.PersonalDefault = nil
	if a.matches(id, id) {
		t.Fatal("missing binding")
	}
}

func TestCloudEnvironmentCommands(t *testing.T) {
	const personal = "11111111-1111-4111-8111-111111111111"
	const team = "22222222-2222-4222-8222-222222222222"
	const project = "33333333-3333-4333-8333-333333333333"
	const eid = "44444444-4444-4444-8444-444444444444"
	const path = "/v1/workspaces/" + team + "/projects"
	const envpath = path + "/" + project + "/environments"
	t.Setenv("SOULINK_CLOUD_TOKEN", "slc_fixture")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer slc_fixture" {
			t.Error("auth")
			w.WriteHeader(401)
			return
		}
		switch r.Method + " " + r.URL.RequestURI() {
		case "GET /v1/workspaces":
			fmt.Fprintf(w, `{"items":[{"id":%q,"name":"alice","kind":"personal"}],"next_cursor":%q}`, personal, personal)
		case "GET /v1/workspaces?cursor=" + personal:
			fmt.Fprintf(w, `{"items":[{"id":%q,"name":"wk1","kind":"team"}]}`, team)
		case "GET /v1/workspaces/" + personal + "/projects":
			fmt.Fprint(w, `{"projects":[{"name":"personal","environments":[{"name":"default","personal_default":true,"suggested_cluster":"west","status":"planned"}]}]}`)
		case "GET " + path:
			fmt.Fprintf(w, `{"projects":[{"name":"proj1","id":%q,"environments":[{"name":"test","id":%q,"cluster":"local","status":"failed"}]}]}`, project, eid)
		case "POST " + path:
			fmt.Fprintf(w, `{"name":"proj1","id":%q}`, project)
		case "POST " + envpath:
			var b struct{ Name, Cluster string }
			if json.NewDecoder(r.Body).Decode(&b) != nil || b.Name != "test" || b.Cluster != "local" {
				t.Error("create body")
			}
			fmt.Fprint(w, `{"name":"test","cluster":"local","status":"planned"}`)
		case "POST " + envpath + "/" + eid + "/provision":
			fmt.Fprint(w, `{"name":"test","namespace":"e-wk1-proj1-test","cluster":"local","status":"provisioning"}`)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	for _, tc := range []struct {
		args, want string
		fail       bool
	}{
		{"env list", "候选 west", false}, {"env list --workspace wk1", "failed", false},
		{"project create proj1 --workspace wk1", project, false},
		{"env create proj1/test --workspace wk1 --cluster local", "planned", false},
		{"env provision proj1/test --workspace wk1", "retry", true},
		{"env retry proj1/test --workspace wk1", "e-wk1-proj1-test", false},
		{"env create proj1/test", "cluster", true}, {"project create Bad", "名称", true},
		{"env list --workspace missing", "未找到", true}, {"env list --workspace=", "空间名称", true},
		{"env --help", "provision", false}, {"__complete env pr", "provision", false},
	} {
		t.Run(tc.args, func(t *testing.T) {
			root := &cobra.Command{Use: "soulink", SilenceErrors: true, SilenceUsage: true}
			addCloudCommands(root, nil, srv.URL+"/v1/kube-sessions")
			var out bytes.Buffer
			root.SetOut(&out)
			root.SetErr(&out)
			root.SetArgs(strings.Fields(tc.args))
			err := root.Execute()
			if err != nil {
				out.WriteString(err.Error())
			}
			if (err != nil) != tc.fail || !strings.Contains(out.String(), tc.want) || strings.Contains(out.String(), "slc_fixture") {
				t.Fatalf("%v %s", err, out.String())
			}
		})
	}
}
