package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/SmadjaPaul/terraform-provider-aiostreams/internal/aiostreams"
	"github.com/SmadjaPaul/terraform-provider-aiostreams/internal/journey"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// fakeAIOStreams mimics the AIOStreams v2.37.0 user API and its search
// endpoint, so the onboarding journey runs offline. It stores the persona PIN
// as a hash, the way the API does, and it refuses the wrong credentials.
type fakeAIOStreams struct {
	uuid     string
	password string
	document json.RawMessage
}

func (f *fakeAIOStreams) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/user":
			if r.Method == http.MethodPost {
				var body struct {
					Password string          `json:"password"`
					Config   json.RawMessage `json:"config"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				f.password = body.Password
				f.document = hashPersonaPins(body.Config)
				w.WriteHeader(http.StatusCreated)
				w.Write([]byte(`{"success":true,"data":{"uuid":"` + f.uuid + `"}}`))
				return
			}
			if !f.authorized(r) {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Write([]byte(`{"success":true,"data":{"userData":` + string(f.document) + `}}`))
		case "/api/v1/search":
			if !f.authorized(r) {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Write([]byte(`{"success":true,"data":{"filtered":0,"results":[],"statistics":[],"errors":[]}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

// authorized reports whether the request carries the credentials of the
// synthetic account.
func (f *fakeAIOStreams) authorized(r *http.Request) bool {
	uuid, password, ok := r.BasicAuth()
	return ok && uuid == f.uuid && password == f.password
}

// clearPIN matches the PIN of a profile in a configuration document.
var clearPIN = regexp.MustCompile(`"lock":"[^"]+"`)

// hashPersonaPins replaces the clear PIN of every profile by a hash.
func hashPersonaPins(document json.RawMessage) json.RawMessage {
	hash := `"lock":"$2a$10$` + strings.Repeat("synthetic", 4) + `"`
	return json.RawMessage(clearPIN.ReplaceAllLiteralString(string(document), hash))
}

// syntheticPlan builds the plan of the synthetic family the journey
// onboards: a primary profile and one non-admin persona protected by a PIN.
func syntheticPlan(t *testing.T) journey.Plan {
	t.Helper()
	persona := testPersonaObject(types.StringValue("viewer"), types.StringValue("Viewer"))
	attributes := persona.Attributes()
	attributes["lock_wo"] = types.StringValue("4321")
	attributes["lock_wo_version"] = types.Int64Value(1)
	family := configurationModel{
		Primary:  testProfileObject("Parent", "", types.Int64Null()),
		Personas: testObjectList(testPersonaTypes(), types.ObjectValueMust(testPersonaTypes(), attributes)),
	}
	document, err := desiredDocument(context.Background(), family, nil)
	if err != nil {
		t.Fatal(err)
	}
	return journey.Plan{
		Password: "synthetic-account-password",
		Document: document,
		Persona:  "viewer",
		PIN:      "4321",
		Title:    "tt9999999",
	}
}

// syntheticClient starts a fake AIOStreams instance and returns a client on
// it.
func syntheticClient(t *testing.T) *aiostreams.Client {
	t.Helper()
	server := httptest.NewServer((&fakeAIOStreams{uuid: "synthetic-uuid"}).handler())
	t.Cleanup(server.Close)
	client, err := aiostreams.New(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

// The onboarding journey of the synthetic account must pass every step: the
// account is created, the login returns the document and refuses a wrong
// password, the family picker offers the non-admin persona with a hashed
// PIN, and the playback entry point of the television answers. A journey
// whose document does not offer the non-admin persona must fail on the
// family picker step: the step reports the defect instead of a PASS it did
// not earn.
func TestOnboardingJourney(t *testing.T) {
	results := journey.Run(context.Background(), journey.Steps(syntheticClient(t), syntheticPlan(t)))
	if len(results) != 4 {
		t.Fatalf("expected four journey steps, got %d", len(results))
	}
	for _, result := range results {
		t.Logf("journey step %s: %s %s", result.Step, result.Status, result.Detail)
		if result.Status != journey.PASS {
			t.Errorf("journey step %s failed: %s", result.Step, result.Detail)
		}
	}

	plan := syntheticPlan(t)
	plan.Persona = "absent"
	for _, result := range journey.Run(context.Background(), journey.Steps(syntheticClient(t), plan)) {
		if result.Step != "profiles/family-picker" {
			continue
		}
		if result.Status != journey.FAIL {
			t.Fatalf("the family picker step must fail on a missing persona, got %s", result.Status)
		}
		return
	}
	t.Fatal("the journey did not run the family picker step")
}

// TestAccAIOStreamsOnboardingJourney runs the journey against a live instance
// reached through the tunnel. It is opt-in: the journey creates a synthetic
// account, and the provider never calls DELETE, so the account stays on the
// instance, which must be disposable.
func TestAccAIOStreamsOnboardingJourney(t *testing.T) {
	if os.Getenv("TF_ACC") != "1" {
		t.Skip("set TF_ACC=1 to run the onboarding journey against a disposable AIOStreams instance")
	}
	endpoint := os.Getenv("AIOSTREAMS_ACC_ENDPOINT")
	password := os.Getenv("AIOSTREAMS_ACC_PASSWORD")
	if endpoint == "" || password == "" {
		t.Fatal("AIOSTREAMS_ACC_PASSWORD and AIOSTREAMS_ACC_ENDPOINT are required when TF_ACC=1")
	}
	client, err := aiostreams.New(endpoint)
	if err != nil {
		t.Fatal("invalid acceptance endpoint")
	}
	if operator := os.Getenv("AIOSTREAMS_OPERATOR_AUTH"); operator != "" {
		username, secret, _ := strings.Cut(operator, ":")
		if err := client.SetOperatorAuth(username, secret); err != nil {
			t.Fatal(err)
		}
	}
	plan := syntheticPlan(t)
	plan.Password = password
	for _, result := range journey.Run(context.Background(), journey.Steps(client, plan)) {
		t.Logf("journey step %s: %s %s", result.Step, result.Status, result.Detail)
		if result.Status != journey.PASS {
			t.Errorf("journey step %s failed: %s", result.Step, result.Detail)
		}
	}
}
