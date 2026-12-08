package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/SmadjaPaul/terraform-provider-aiostreams/internal/aiostreams"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// The provider replaces the whole UserData document on every write. Three
// views of the same document make this safe: the merge that builds the
// document to send, the projection that detects a concurrent change and the
// comparison that verifies the document after the PUT.

// userDataAPI serves the UserData API like AIOStreams does: the reads answer
// with the stored document and a write stores the document the provider sent.
// The recorder keeps the writes, so a test can prove what the provider did not
// send.
type userDataAPI struct {
	mutex      sync.Mutex
	stored     json.RawMessage
	afterWrite json.RawMessage
	putStatus  int
	written    []json.RawMessage
}

// serve starts the offline API and returns its server.
func (api *userDataAPI) serve(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api.mutex.Lock()
		defer api.mutex.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case http.MethodGet:
			w.Write([]byte(`{"success":true,"data":{"userData":` + string(api.stored) + `}}`))
		case http.MethodPut:
			var body struct {
				Config json.RawMessage `json:"config"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			api.written = append(api.written, body.Config)
			if api.putStatus != 0 {
				// The API rejects the document and echoes it back: a provider
				// that surfaced the body of the answer would expose the
				// write-only values the document carries.
				w.WriteHeader(api.putStatus)
				w.Write(body.Config)
				return
			}
			if api.afterWrite != nil {
				api.stored = api.afterWrite
			} else {
				api.stored = body.Config
			}
			w.Write([]byte(`{"success":true,"data":{"uuid":"test-uuid"}}`))
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

// writeCount returns the number of documents the provider sent.
func (api *userDataAPI) writeCount() int {
	api.mutex.Lock()
	defer api.mutex.Unlock()
	return len(api.written)
}

// lastWrite returns the last document the provider sent.
func (api *userDataAPI) lastWrite(t *testing.T) map[string]any {
	t.Helper()
	api.mutex.Lock()
	defer api.mutex.Unlock()
	if len(api.written) == 0 {
		t.Fatal("the provider sent no document")
	}
	return decodeDocument(t, string(api.written[len(api.written)-1]))
}

// testUserDataClient returns a client bound to an offline API.
func testUserDataClient(t *testing.T, server *httptest.Server) *aiostreams.Client {
	t.Helper()
	client, err := aiostreams.New(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client.HTTP = server.Client()
	return client
}

// runUpdate applies a configuration against an offline API and returns the
// response of the provider.
func runUpdate(t *testing.T, ctx context.Context, client *aiostreams.Client, config, state configurationModel) *resource.UpdateResponse {
	t.Helper()
	resourceSchema := testConfigurationSchema(t)
	previousState := testStateValue(t, ctx, resourceSchema, state)
	response := &resource.UpdateResponse{State: previousState}
	implementation := &configurationResource{client: client, provider: &Provider{password: "read-password"}}
	implementation.Update(ctx, resource.UpdateRequest{
		Config: testConfigValue(t, ctx, resourceSchema, config),
		Plan:   tfsdk.Plan{Schema: resourceSchema, Raw: previousState.Raw},
		State:  previousState,
	}, response)
	return response
}

// publishedState returns the state the provider published.
func publishedState(t *testing.T, ctx context.Context, response *resource.UpdateResponse) configurationModel {
	t.Helper()
	var published configurationModel
	if diags := response.State.Get(ctx, &published); diags.HasError() {
		t.Fatalf("cannot read the published state: %v", diags)
	}
	return published
}

// testUpdateFixture returns the configuration and the state of a resource.
func testUpdateFixture(remote json.RawMessage) (configurationModel, configurationModel) {
	config := testConfigurationModel()
	config.PasswordWO = types.StringValue("write-only-password")
	config.PasswordWOVersion = types.Int64Value(1)
	config.ConfigurationJSON = types.StringValue(`{"formatter":{"id":"torbox"}}`)
	state := config
	state.PasswordWO = types.StringNull()
	state.UUID = types.StringValue("test-uuid")
	state.ManagedFingerprint = types.StringValue(managedFingerprintForConfig(remote, state))
	return config, state
}

// updateWithServiceSecret applies a configuration holding a write-only service
// credential against an offline API and returns the response of the provider.
func updateWithServiceSecret(t *testing.T, ctx context.Context, api *userDataAPI, remote json.RawMessage, secret string) *resource.UpdateResponse {
	t.Helper()
	client := testUserDataClient(t, api.serve(t))
	config, state := testUpdateFixture(remote)
	attributes := testServiceObject(types.StringValue("torbox")).Attributes()
	attributes["credentials_json_wo"] = types.StringValue(`{"apiKey":"` + secret + `"}`)
	config.Services = testObjectList(testServiceTypes(), types.ObjectValueMust(testServiceTypes(), attributes))
	return runUpdate(t, ctx, client, config, state)
}

// The remote document changed after the last refresh. The provider must refuse
// the write: a PUT would overwrite a change it never saw.
func TestUpdateSendsNoDocumentAfterADetectedConcurrentChange(t *testing.T) {
	ctx := context.Background()
	api := &userDataAPI{stored: json.RawMessage(`{"formatter":{"id":"other"}}`)}
	client := testUserDataClient(t, api.serve(t))
	config, state := testUpdateFixture(json.RawMessage(`{"formatter":{"id":"torbox"}}`))

	response := runUpdate(t, ctx, client, config, state)

	if !response.Diagnostics.HasError() {
		t.Fatal("the update must refuse a document that changed since the last refresh")
	}
	if summary := response.Diagnostics.Errors()[0].Summary(); !strings.Contains(summary, "Concurrent AIOStreams update detected") {
		t.Fatalf("unexpected diagnostic: %s", summary)
	}
	if count := api.writeCount(); count != 0 {
		t.Fatalf("the provider sent %d documents after a detected concurrent change", count)
	}
}

// The API does not persist what the provider sent. The verification after the
// PUT must fail and the state must not advance: the next plan must see the
// document as it is, not as it was asked.
func TestUpdateDoesNotAdvanceTheStateAfterADivergentReRead(t *testing.T) {
	ctx := context.Background()
	api := &userDataAPI{
		stored:     json.RawMessage(`{"formatter":{"id":"torbox"}}`),
		afterWrite: json.RawMessage(`{"formatter":{"id":"other"}}`),
	}
	client := testUserDataClient(t, api.serve(t))
	config, state := testUpdateFixture(json.RawMessage(`{"formatter":{"id":"torbox"}}`))

	response := runUpdate(t, ctx, client, config, state)

	if !response.Diagnostics.HasError() {
		t.Fatal("the verification of the document must fail when the API persisted another one")
	}
	if summary := response.Diagnostics.Errors()[0].Summary(); !strings.Contains(summary, "verification mismatch") {
		t.Fatalf("unexpected diagnostic: %s", summary)
	}
	if count := api.writeCount(); count != 1 {
		t.Fatalf("the provider sent %d documents, expected one", count)
	}
	published := publishedState(t, ctx, response)
	if published.ManagedFingerprint.ValueString() != state.ManagedFingerprint.ValueString() {
		t.Fatalf("the state must not advance after a divergent re-read: %q", published.ManagedFingerprint.ValueString())
	}
	if published.UUID.ValueString() != state.UUID.ValueString() {
		t.Fatalf("the state must keep its UUID: %q", published.UUID.ValueString())
	}
}

// The fields the provider does not manage must survive the write: they are
// part of the document sent to AIOStreams, not only of the document read.
func TestUpdateKeepsTheUnmanagedFieldsInTheDocumentItSends(t *testing.T) {
	ctx := context.Background()
	remote := json.RawMessage(`{"uuid":"test-uuid","formatter":{"id":"torbox"},"futureField":{"keep":true},"catalogModifications":[{"id":"cinemeta","type":"movie","name":"Cinemeta","shuffle":true}]}`)
	api := &userDataAPI{stored: remote}
	client := testUserDataClient(t, api.serve(t))
	config, state := testUpdateFixture(remote)

	attributes := testCatalogObject(types.StringValue("cinemeta"), types.StringValue("movie")).Attributes()
	attributes["name"] = types.StringValue("Cinemeta Movies")
	config.Catalogs = testObjectList(testCatalogTypes(), types.ObjectValueMust(testCatalogTypes(), attributes))

	response := runUpdate(t, ctx, client, config, state)
	if response.Diagnostics.HasError() {
		t.Fatalf("the update failed: %v", response.Diagnostics)
	}

	sent := api.lastWrite(t)
	if sent["futureField"].(map[string]any)["keep"] != true {
		t.Fatalf("an unmanaged top-level field must survive the write: %#v", sent["futureField"])
	}
	modifications, ok := sent["catalogModifications"].([]any)
	if !ok || len(modifications) != 1 {
		t.Fatalf("the catalog modifications were not written: %#v", sent["catalogModifications"])
	}
	entry := modifications[0].(map[string]any)
	if entry["shuffle"] != true {
		t.Fatalf("an unmanaged field of a managed list entry must survive the write: %#v", entry)
	}
	if entry["name"] != "Cinemeta Movies" {
		t.Fatalf("the configured attribute must replace the remote one: %#v", entry)
	}
}

// A write-only value is sent to the API, but it never enters the fingerprint
// published in the state: two different secrets produce the same fingerprint.
// No diagnostic may expose it either, on a path that really fails.
func TestUpdateSendsTheWriteOnlySecretAndKeepsItOutOfTheFingerprint(t *testing.T) {
	ctx := context.Background()
	remote := json.RawMessage(`{"services":[{"id":"torbox","credentials":{"apiKey":"remote"}}]}`)

	fingerprintForSecret := func(secret string) string {
		t.Helper()
		api := &userDataAPI{stored: remote}

		response := updateWithServiceSecret(t, ctx, api, remote, secret)
		if response.Diagnostics.HasError() {
			t.Fatalf("the update failed: %v", response.Diagnostics)
		}

		sent := api.lastWrite(t)
		services, ok := sent["services"].([]any)
		if !ok || len(services) != 1 {
			t.Fatalf("the services were not written: %#v", sent["services"])
		}
		credentials, ok := services[0].(map[string]any)["credentials"].(map[string]any)
		if !ok || credentials["apiKey"] != secret {
			t.Fatalf("the write-only credential must reach the API: %#v", services[0])
		}
		return publishedState(t, ctx, response).ManagedFingerprint.ValueString()
	}

	first := fingerprintForSecret("secret-one")
	second := fingerprintForSecret("secret-two")

	if first == "" {
		t.Fatal("the update must publish a fingerprint")
	}
	if first != second {
		t.Fatalf("the write-only value changed the published fingerprint: %q and %q", first, second)
	}

	// The API stores another document than the one it received: the
	// verification after the PUT fails and the provider reports it. The
	// document it holds carries the write-only value, so the diagnostic of a
	// real failure must not expose it.
	secret := "secret-exposed"
	api := &userDataAPI{
		stored:     remote,
		afterWrite: json.RawMessage(`{"services":[{"id":"torbox","credentials":{"apiKey":"` + secret + `"}}],"formatter":{"id":"other"}}`),
	}
	response := updateWithServiceSecret(t, ctx, api, remote, secret)

	if !response.Diagnostics.HasError() {
		t.Fatal("the verification of the document must fail when the API persisted another one")
	}
	if summary := response.Diagnostics.Errors()[0].Summary(); !strings.Contains(summary, "verification mismatch") {
		t.Fatalf("unexpected diagnostic: %s", summary)
	}
	for _, diagnostic := range response.Diagnostics {
		if strings.Contains(diagnostic.Summary()+diagnostic.Detail(), secret) {
			t.Fatalf("a diagnostic exposed the write-only value: %s", diagnostic.Summary())
		}
	}

	// The API rejects the document and echoes it back. The body of the answer
	// holds the write-only value, and the provider must not surface it either.
	api = &userDataAPI{stored: remote, putStatus: http.StatusInternalServerError}
	response = updateWithServiceSecret(t, ctx, api, remote, secret)

	if !response.Diagnostics.HasError() {
		t.Fatal("the update must fail when the API rejects the document")
	}
	if summary := response.Diagnostics.Errors()[0].Summary(); !strings.Contains(summary, "update failed") {
		t.Fatalf("unexpected diagnostic: %s", summary)
	}
	for _, diagnostic := range response.Diagnostics {
		if strings.Contains(diagnostic.Summary()+diagnostic.Detail(), secret) {
			t.Fatalf("a diagnostic exposed the write-only value: %s", diagnostic.Summary())
		}
	}
}

// The projection of the fingerprint keeps the whole subtree of a managed key:
// an unmanaged field of a managed list entry takes part in the drift detection,
// while an unmanaged top-level field does not. The merge preserves both.
func TestManagedFingerprintIncludesTheUnmanagedFieldsOfAManagedList(t *testing.T) {
	managed := json.RawMessage(`{"catalogModifications":[{"id":"cinemeta","type":"movie","shuffle":true}]}`)
	changed := json.RawMessage(`{"catalogModifications":[{"id":"cinemeta","type":"movie","shuffle":false}]}`)
	withUnknownField := json.RawMessage(`{"catalogModifications":[{"id":"cinemeta","type":"movie","shuffle":true}],"futureField":{"keep":true}}`)

	if managedFingerprint(managed) == managedFingerprint(changed) {
		t.Fatal("an unmanaged field of a managed list entry must take part in the drift detection")
	}
	if managedFingerprint(managed) != managedFingerprint(withUnknownField) {
		t.Fatal("an unmanaged top-level field must stay out of the drift detection")
	}
}
