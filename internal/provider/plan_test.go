package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SmadjaPaul/terraform-provider-aiostreams/internal/aiostreams"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// The managed fingerprint is computed on the remote UserData merged with the
// configuration, because the provider preserves the managed fields the
// configuration does not declare. The plan cannot predict that value without
// the remote document: the planned value must therefore stay unknown, or hold
// the value the apply publishes, otherwise Terraform refuses the result with
// "Provider produced inconsistent result after apply".

// testUserDataServer serves one UserData document and stores the documents
// written by the provider, like the AIOStreams API does.
func testUserDataServer(t *testing.T, document string) *httptest.Server {
	t.Helper()
	stored := json.RawMessage(document)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case http.MethodGet:
			w.Write([]byte(`{"success":true,"data":{"userData":` + string(stored) + `}}`))
		case http.MethodPut:
			var body struct {
				Config json.RawMessage `json:"config"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			stored = body.Config
			w.Write([]byte(`{"success":true,"data":{"uuid":"test-uuid"}}`))
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

// testConfigurationModel returns a configuration model with every attribute
// set to its null value, so a test only fills the fields it uses.
func testConfigurationModel() configurationModel {
	return configurationModel{
		UUID:               types.StringNull(),
		PasswordWO:         types.StringNull(),
		PasswordWOVersion:  types.Int64Null(),
		ConfigurationJSON:  types.StringNull(),
		SecretsJSONWO:      types.StringNull(),
		FiltersJSON:        types.StringNull(),
		PreferencesJSON:    types.StringNull(),
		PreferredLanguages: types.ListNull(types.StringType),
		PreferredSubtitles: types.ListNull(types.StringType),
		Services:           types.ListNull(types.ObjectType{AttrTypes: testServiceTypes()}),
		Addons:             types.ListNull(types.ObjectType{AttrTypes: testAddonTypes()}),
		Catalogs:           types.ListNull(types.ObjectType{AttrTypes: testCatalogTypes()}),
		Templates:          types.ListNull(types.ObjectType{AttrTypes: testTemplateTypes()}),
		Primary:            types.ObjectNull(testProfileTypes()),
		Personas:           types.ListNull(types.ObjectType{AttrTypes: testPersonaTypes()}),
		ManagedFingerprint: types.StringNull(),
	}
}

// testConfigurationSchema returns the schema of the configuration resource.
func testConfigurationSchema(t *testing.T) schema.Schema {
	t.Helper()
	response := &resource.SchemaResponse{}
	NewConfigurationResource().Schema(context.Background(), resource.SchemaRequest{}, response)
	return response.Schema
}

// testStateValue converts a configuration model into the state Terraform hands
// to the provider.
func testStateValue(t *testing.T, ctx context.Context, resourceSchema schema.Schema, model configurationModel) tfsdk.State {
	t.Helper()
	state := tfsdk.State{Schema: resourceSchema}
	if diags := state.Set(ctx, &model); diags.HasError() {
		t.Fatalf("cannot build the resource state: %v", diags)
	}
	return state
}

// testEmptyState returns the state of a resource that does not exist yet.
func testEmptyState(t *testing.T, ctx context.Context, resourceSchema schema.Schema) tfsdk.State {
	t.Helper()
	state := tfsdk.State{Schema: resourceSchema}
	state.RemoveResource(ctx)
	return state
}

// testConfigValue converts a configuration model into the configuration
// Terraform hands to the provider.
func testConfigValue(t *testing.T, ctx context.Context, resourceSchema schema.Schema, model configurationModel) tfsdk.Config {
	t.Helper()
	state := testStateValue(t, ctx, resourceSchema, model)
	return tfsdk.Config{Schema: resourceSchema, Raw: state.Raw}
}

// testPlannedFingerprint returns the managed fingerprint the plan publishes,
// and nil when the plan leaves it unknown.
func testPlannedFingerprint(t *testing.T, ctx context.Context, resourceSchema schema.Schema, config configurationModel, state tfsdk.State) *string {
	t.Helper()
	planned := config
	planned.UUID = types.StringNull()
	planned.ManagedFingerprint = types.StringNull()
	plan := tfsdk.Plan{Schema: resourceSchema, Raw: testStateValue(t, ctx, resourceSchema, planned).Raw}

	implementation := &configurationResource{}
	response := &resource.ModifyPlanResponse{Plan: plan}
	implementation.ModifyPlan(ctx, resource.ModifyPlanRequest{
		Config: testConfigValue(t, ctx, resourceSchema, config),
		Plan:   response.Plan,
		State:  state,
	}, response)
	if response.Diagnostics.HasError() {
		t.Fatalf("the plan modification failed: %v", response.Diagnostics)
	}
	var fingerprint types.String
	if diags := response.Plan.GetAttribute(ctx, path.Root("managed_fingerprint"), &fingerprint); diags.HasError() {
		t.Fatalf("cannot read the planned fingerprint: %v", diags)
	}
	if fingerprint.IsNull() || fingerprint.IsUnknown() {
		return nil
	}
	value := fingerprint.ValueString()
	return &value
}

// testAppliedFingerprint returns the managed fingerprint the apply publishes,
// computed on the document the AIOStreams API returns.
func testAppliedFingerprint(t *testing.T, ctx context.Context, resourceSchema schema.Schema, config configurationModel, state tfsdk.State, client *aiostreams.Client) string {
	t.Helper()
	implementation := &configurationResource{client: client, provider: &Provider{password: "read-password"}}
	response := &resource.UpdateResponse{State: state}
	implementation.Update(ctx, resource.UpdateRequest{
		Config: testConfigValue(t, ctx, resourceSchema, config),
		Plan:   tfsdk.Plan{Schema: resourceSchema, Raw: state.Raw},
		State:  state,
	}, response)
	if response.Diagnostics.HasError() {
		t.Fatalf("the update failed: %v", response.Diagnostics)
	}
	var updated configurationModel
	if diags := response.State.Get(ctx, &updated); diags.HasError() {
		t.Fatalf("cannot read the updated state: %v", diags)
	}
	return updated.ManagedFingerprint.ValueString()
}

// A remote document that carries managed fields the configuration does not
// declare must not produce a planned fingerprint that differs from the one the
// apply publishes.
func TestModifyPlanPublishesTheFingerprintTheApplyStores(t *testing.T) {
	ctx := context.Background()
	remote := `{"uuid":"test-uuid","formatter":{"id":"torbox"},"services":[{"id":"torbox","credentials":{}}],"presets":[{"type":"cinemeta","instanceId":"cinemeta","enabled":true,"options":{}}]}`
	server := testUserDataServer(t, remote)
	client, err := aiostreams.New(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client.HTTP = server.Client()

	config := testConfigurationModel()
	config.PasswordWO = types.StringValue("write-only-password")
	config.PasswordWOVersion = types.Int64Value(1)
	config.ConfigurationJSON = types.StringValue(`{"formatter":{"id":"torbox"}}`)

	state := testConfigurationModel()
	state.UUID = types.StringValue("test-uuid")
	state.PasswordWOVersion = types.Int64Value(1)
	state.ConfigurationJSON = types.StringValue(`{"formatter":{"id":"torbox"}}`)
	state.ManagedFingerprint = types.StringValue(managedFingerprintForConfig(json.RawMessage(remote), state))

	resourceSchema := testConfigurationSchema(t)
	planned := testPlannedFingerprint(t, ctx, resourceSchema, config, testStateValue(t, ctx, resourceSchema, state))
	applied := testAppliedFingerprint(t, ctx, resourceSchema, config, testStateValue(t, ctx, resourceSchema, state), client)

	if planned != nil && *planned != applied {
		t.Fatalf("the planned fingerprint %q differs from the applied fingerprint %q", *planned, applied)
	}
}

// The configuration did not change: the plan keeps the fingerprint of the
// state, so a refresh alone never shows a difference.
func TestModifyPlanKeepsTheStateFingerprintWhenTheConfigurationDidNotChange(t *testing.T) {
	ctx := context.Background()
	remote := `{"uuid":"test-uuid","formatter":{"id":"torbox"},"services":[{"id":"torbox","credentials":{}}]}`

	config := testConfigurationModel()
	config.PasswordWO = types.StringValue("write-only-password")
	config.PasswordWOVersion = types.Int64Value(1)
	config.ConfigurationJSON = types.StringValue(`{"formatter":{"id":"torbox"}}`)

	state := testConfigurationModel()
	state.UUID = types.StringValue("test-uuid")
	state.PasswordWOVersion = types.Int64Value(1)
	state.ConfigurationJSON = types.StringValue(`{"formatter":{"id":"torbox"}}`)
	state.ManagedFingerprint = types.StringValue(managedFingerprintForConfig(json.RawMessage(remote), state))

	resourceSchema := testConfigurationSchema(t)
	planned := testPlannedFingerprint(t, ctx, resourceSchema, config, testStateValue(t, ctx, resourceSchema, state))
	if planned == nil {
		t.Fatal("the plan must keep the fingerprint of the state")
	}
	if *planned != state.ManagedFingerprint.ValueString() {
		t.Fatalf("the planned fingerprint %q differs from the fingerprint of the state %q", *planned, state.ManagedFingerprint.ValueString())
	}
}

// The configuration changed: the fingerprint of the merged remote document
// cannot be predicted, the plan must leave it unknown.
func TestModifyPlanLeavesTheFingerprintUnknownWhenTheConfigurationChanged(t *testing.T) {
	ctx := context.Background()
	remote := `{"uuid":"test-uuid","formatter":{"id":"torbox"}}`

	config := testConfigurationModel()
	config.PasswordWO = types.StringValue("write-only-password")
	config.PasswordWOVersion = types.Int64Value(1)
	config.ConfigurationJSON = types.StringValue(`{"formatter":{"id":"other"}}`)

	state := testConfigurationModel()
	state.UUID = types.StringValue("test-uuid")
	state.PasswordWOVersion = types.Int64Value(1)
	state.ConfigurationJSON = types.StringValue(`{"formatter":{"id":"torbox"}}`)
	state.ManagedFingerprint = types.StringValue(managedFingerprintForConfig(json.RawMessage(remote), state))

	resourceSchema := testConfigurationSchema(t)
	planned := testPlannedFingerprint(t, ctx, resourceSchema, config, testStateValue(t, ctx, resourceSchema, state))
	if planned != nil {
		t.Fatalf("the planned fingerprint %q must stay unknown", *planned)
	}
}

// A configuration that does not exist yet has no remote document to merge: the
// plan must leave the fingerprint unknown.
func TestModifyPlanLeavesTheFingerprintUnknownOnCreate(t *testing.T) {
	ctx := context.Background()
	config := testConfigurationModel()
	config.PasswordWO = types.StringValue("write-only-password")
	config.PasswordWOVersion = types.Int64Value(1)
	config.ConfigurationJSON = types.StringValue(`{"formatter":{"id":"torbox"}}`)

	resourceSchema := testConfigurationSchema(t)
	planned := testPlannedFingerprint(t, ctx, resourceSchema, config, testEmptyState(t, ctx, resourceSchema))
	if planned != nil {
		t.Fatalf("the planned fingerprint %q must stay unknown", *planned)
	}
}

// The concurrent change detection keeps its behaviour: it refuses an update
// based on a stale state, and it stays silent on an unchanged document.
func TestConcurrentChangeDetectionKeepsItsBehaviour(t *testing.T) {
	remote := json.RawMessage(`{"formatter":{"id":"torbox"}}`)
	other := json.RawMessage(`{"formatter":{"id":"other"}}`)

	state := testConfigurationModel()
	state.ConfigurationJSON = types.StringValue(`{"formatter":{"id":"torbox"}}`)
	state.ManagedFingerprint = types.StringValue(managedFingerprintForConfig(remote, state))

	if !concurrentChangeDetected(state, other) {
		t.Fatal("a remote change must block an update based on a stale state")
	}
	if concurrentChangeDetected(state, remote) {
		t.Fatal("an unchanged remote document must not block an update")
	}

	fresh := testConfigurationModel()
	if concurrentChangeDetected(fresh, other) {
		t.Fatal("a state without a fingerprint cannot detect a concurrent change")
	}
}

// The write-only service credentials are redacted as a whole: they cannot
// change the fingerprint, so the plan still keeps the fingerprint of the state.
func TestModifyPlanKeepsTheStateFingerprintWithWriteOnlyCredentials(t *testing.T) {
	ctx := context.Background()
	remote := `{"uuid":"test-uuid","services":[{"id":"torbox","credentials":{"apiKey":"secret"}}]}`

	config := testConfigurationModel()
	config.PasswordWO = types.StringValue("write-only-password")
	config.PasswordWOVersion = types.Int64Value(1)
	config.Services = testObjectList(testServiceTypes(), types.ObjectValueMust(testServiceTypes(), map[string]attr.Value{
		"id":                  types.StringValue("torbox"),
		"enabled":             types.BoolNull(),
		"credentials_json_wo": types.StringValue(`{"apiKey":"secret"}`),
	}))

	state := testConfigurationModel()
	state.UUID = types.StringValue("test-uuid")
	state.PasswordWOVersion = types.Int64Value(1)
	state.Services = testObjectList(testServiceTypes(), testServiceObject(types.StringValue("torbox")))
	state.ManagedFingerprint = types.StringValue(managedFingerprintForConfig(json.RawMessage(remote), state))

	resourceSchema := testConfigurationSchema(t)
	planned := testPlannedFingerprint(t, ctx, resourceSchema, config, testStateValue(t, ctx, resourceSchema, state))
	if planned == nil {
		t.Fatal("the plan must keep the fingerprint of the state")
	}
	if *planned != state.ManagedFingerprint.ValueString() {
		t.Fatalf("the planned fingerprint %q differs from the fingerprint of the state %q", *planned, state.ManagedFingerprint.ValueString())
	}
}

// The write-only profile PIN is redacted and is only applied when its version
// changes: the plan keeps the fingerprint of the state.
func TestModifyPlanKeepsTheStateFingerprintWithAProfilePIN(t *testing.T) {
	ctx := context.Background()
	remote := `{"uuid":"test-uuid","jellyfin":{"primary":{"name":"Paul","lock":"$2b$10$remote-user-pin-hash"}}}`

	config := testConfigurationModel()
	config.PasswordWO = types.StringValue("write-only-password")
	config.PasswordWOVersion = types.Int64Value(1)
	config.Primary = testProfileObject("Paul", "1234", types.Int64Value(1))

	state := testConfigurationModel()
	state.UUID = types.StringValue("test-uuid")
	state.PasswordWOVersion = types.Int64Value(1)
	state.Primary = testPreviousProfile("Paul", 1)
	state.ManagedFingerprint = types.StringValue(managedFingerprintForConfig(json.RawMessage(remote), state))

	resourceSchema := testConfigurationSchema(t)
	planned := testPlannedFingerprint(t, ctx, resourceSchema, config, testStateValue(t, ctx, resourceSchema, state))
	if planned == nil {
		t.Fatal("the plan must keep the fingerprint of the state")
	}
	if *planned != state.ManagedFingerprint.ValueString() {
		t.Fatalf("the planned fingerprint %q differs from the fingerprint of the state %q", *planned, state.ManagedFingerprint.ValueString())
	}
}

// The write-only secret overlay reaches the managed document: the plan cannot
// predict the fingerprint of the merged remote document and leaves it unknown.
func TestModifyPlanLeavesTheFingerprintUnknownWithASecretOverlay(t *testing.T) {
	ctx := context.Background()
	remote := `{"uuid":"test-uuid","apiKey":"secret"}`

	config := testConfigurationModel()
	config.PasswordWO = types.StringValue("write-only-password")
	config.PasswordWOVersion = types.Int64Value(1)
	config.SecretsJSONWO = types.StringValue(`{"apiKey":"secret"}`)

	state := testConfigurationModel()
	state.UUID = types.StringValue("test-uuid")
	state.PasswordWOVersion = types.Int64Value(1)
	state.ManagedFingerprint = types.StringValue(managedFingerprintForConfig(json.RawMessage(remote), state))

	resourceSchema := testConfigurationSchema(t)
	planned := testPlannedFingerprint(t, ctx, resourceSchema, config, testStateValue(t, ctx, resourceSchema, state))
	if planned != nil {
		t.Fatalf("the planned fingerprint %q must stay unknown", *planned)
	}
}

// A value another resource computes leaves the managed document undetermined:
// the plan must leave the fingerprint unknown.
func TestModifyPlanLeavesTheFingerprintUnknownWhenTheConfigurationIsNotKnown(t *testing.T) {
	ctx := context.Background()
	remote := `{"uuid":"test-uuid","preferredLanguages":["fr"]}`

	config := testConfigurationModel()
	config.PasswordWO = types.StringValue("write-only-password")
	config.PasswordWOVersion = types.Int64Value(1)
	config.PreferredLanguages = types.ListUnknown(types.StringType)

	state := testConfigurationModel()
	state.UUID = types.StringValue("test-uuid")
	state.PasswordWOVersion = types.Int64Value(1)
	state.PreferredLanguages = types.ListValueMust(types.StringType, []attr.Value{types.StringValue("fr")})
	state.ManagedFingerprint = types.StringValue(managedFingerprintForConfig(json.RawMessage(remote), state))

	resourceSchema := testConfigurationSchema(t)
	planned := testPlannedFingerprint(t, ctx, resourceSchema, config, testStateValue(t, ctx, resourceSchema, state))
	if planned != nil {
		t.Fatalf("the planned fingerprint %q must stay unknown", *planned)
	}
}
