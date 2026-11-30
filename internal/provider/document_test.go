package provider

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func testProfileTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"name":            types.StringType,
		"avatar":          types.StringType,
		"variants":        types.ListType{ElemType: types.StringType},
		"trackers":        types.ListType{ElemType: types.StringType},
		"hidden":          types.BoolType,
		"lock_wo":         types.StringType,
		"lock_wo_version": types.Int64Type,
	}
}

func testProfileObject(name, lock string, version attr.Value) types.Object {
	values := map[string]attr.Value{
		"name":            types.StringValue(name),
		"avatar":          types.StringNull(),
		"variants":        types.ListNull(types.StringType),
		"trackers":        types.ListNull(types.StringType),
		"hidden":          types.BoolNull(),
		"lock_wo":         types.StringValue(lock),
		"lock_wo_version": version,
	}
	return types.ObjectValueMust(testProfileTypes(), values)
}

func testPreviousProfile(name string, version int64) types.Object {
	return testProfileObject(name, "", types.Int64Value(version))
}

func TestDesiredDocumentPreservesUnknownRemoteFields(t *testing.T) {
	config := configurationModel{
		ConfigurationJSON: types.StringValue(`{"jellyfin":{"primary":{"name":"Paul"}}}`),
	}
	remote := json.RawMessage(`{"uuid":"11111111-1111-1111-1111-111111111111","futureField":{"keep":true},"presets":[{"type":"cinemeta","instanceId":"cinemeta","enabled":true,"options":{}}]}`)

	got, err := desiredDocument(context.Background(), config, remote)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(got, &document); err != nil {
		t.Fatal(err)
	}
	if document["futureField"].(map[string]any)["keep"] != true {
		t.Fatal("unknown remote field was not preserved")
	}
	if document["presets"] == nil {
		t.Fatal("remote presets were not preserved")
	}
	primary := document["jellyfin"].(map[string]any)["primary"].(map[string]any)
	if primary["name"] != "Paul" {
		t.Fatalf("primary profile not overlaid: %#v", primary)
	}
}

func TestDesiredDocumentDropsLegacyCatalogModificationsForNativePresets(t *testing.T) {
	config := configurationModel{
		ConfigurationJSON: types.StringValue(`{"presets":[{"type":"tmdb-addon","instanceId":"smadja-tmdb","enabled":true,"options":{}}]}`),
	}
	remote := json.RawMessage(`{"catalogModifications":[{"id":"cinemeta","type":"movie"}],"futureField":{"keep":true}}`)

	got, err := desiredDocument(context.Background(), config, remote)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(got, &document); err != nil {
		t.Fatal(err)
	}
	if _, ok := document["catalogModifications"]; ok {
		t.Fatal("legacy catalog modifications must not survive a native preset transition")
	}
	if document["futureField"].(map[string]any)["keep"] != true {
		t.Fatal("unknown remote fields must remain preserved")
	}
}

func TestDesiredDocumentPreservesCatalogModificationsWithoutNativePresetOwner(t *testing.T) {
	config := configurationModel{
		ConfigurationJSON: types.StringValue(`{"formatter":{"id":"tamtaro"}}`),
	}
	remote := json.RawMessage(`{"catalogModifications":[{"id":"cinemeta","type":"movie"}]}`)

	got, err := desiredDocument(context.Background(), config, remote)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(got, &document); err != nil {
		t.Fatal(err)
	}
	if _, ok := document["catalogModifications"]; !ok {
		t.Fatal("catalog modifications must remain when no native preset document owns the boundary")
	}
}

func TestPublicJSONRejectsSecretFields(t *testing.T) {
	config := configurationModel{
		ConfigurationJSON: types.StringValue(`{"tmdbApiKey":"must-not-be-state"}`),
	}
	_, err := desiredDocument(context.Background(), config, nil)
	if err == nil || !strings.Contains(err.Error(), "write-only") {
		t.Fatalf("expected secret rejection, got %v", err)
	}
}

func TestManagedFingerprintDoesNotContainSecretMaterial(t *testing.T) {
	first := json.RawMessage(`{"uuid":"a","services":[{"id":"torbox","credentials":{"apiKey":"one"}}],"presets":[]}`)
	second := json.RawMessage(`{"uuid":"b","services":[{"id":"torbox","credentials":{"apiKey":"two"}}],"presets":[]}`)
	if managedFingerprint(first) != managedFingerprint(second) {
		t.Fatal("credential value changed the non-secret fingerprint")
	}
	if strings.Contains(managedFingerprint(first), "one") || strings.Contains(managedFingerprint(first), "two") {
		t.Fatal("secret material entered fingerprint")
	}
}

func TestManagedFingerprintIgnoresUnknownFields(t *testing.T) {
	base := json.RawMessage(`{"formatter":{"type":"torbox"},"futureField":{"version":1}}`)
	changed := json.RawMessage(`{"formatter":{"type":"torbox"},"futureField":{"version":2}}`)
	if managedFingerprint(base) != managedFingerprint(changed) {
		t.Fatal("unknown remote fields must not create managed drift")
	}
}

func TestManagedFingerprintIncludesConfiguredJSONFields(t *testing.T) {
	config := configurationModel{FiltersJSON: types.StringValue(`{"hideErrors":true}`)}
	first := json.RawMessage(`{"hideErrors":true}`)
	second := json.RawMessage(`{"hideErrors":false}`)
	if managedFingerprintForConfig(first, config) == managedFingerprintForConfig(second, config) {
		t.Fatal("configured JSON fields must participate in drift detection")
	}
}

func TestPinBootstrapIsNotReappliedWhenVersionIsUnchanged(t *testing.T) {
	config := configurationModel{
		Primary: testProfileObject("Paul", "1234", types.Int64Value(1)),
	}
	previous := configurationModel{Primary: testPreviousProfile("Paul", 1)}
	remote := json.RawMessage(`{"jellyfin":{"primary":{"name":"Paul","lock":"$2b$10$remote-user-pin-hash"}}}`)

	got, err := desiredDocumentForUpdate(context.Background(), config, remote, &previous)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(got, &document); err != nil {
		t.Fatal(err)
	}
	primary := document["jellyfin"].(map[string]any)["primary"].(map[string]any)
	if primary["lock"] != "$2b$10$remote-user-pin-hash" {
		t.Fatalf("remote PIN hash was overwritten: %#v", primary["lock"])
	}
}

func TestPinBootstrapAppliesWhenVersionChanges(t *testing.T) {
	config := configurationModel{Primary: testProfileObject("Paul", "1234", types.Int64Value(2))}
	previous := configurationModel{Primary: testPreviousProfile("Paul", 1)}
	remote := json.RawMessage(`{"jellyfin":{"primary":{"name":"Paul","lock":"$2b$10$remote-user-pin-hash"}}}`)

	got, err := desiredDocumentForUpdate(context.Background(), config, remote, &previous)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(got, &document); err != nil {
		t.Fatal(err)
	}
	primary := document["jellyfin"].(map[string]any)["primary"].(map[string]any)
	if primary["lock"] != "1234" {
		t.Fatalf("version change did not request a PIN rotation: %#v", primary["lock"])
	}
}

func TestPinBootstrapRequiresVersion(t *testing.T) {
	config := configurationModel{Primary: testProfileObject("Paul", "1234", types.Int64Null())}
	attrs := config.Primary.Attributes()
	config.Primary = types.ObjectValueMust(testProfileTypes(), attrs)
	if _, err := desiredDocument(context.Background(), config, nil); err == nil || !strings.Contains(err.Error(), "lock_wo_version") {
		t.Fatalf("expected lock version validation, got %v", err)
	}
}

func TestConcurrentChangeDetected(t *testing.T) {
	state := configurationModel{
		ConfigurationJSON:  types.StringValue(`{"formatter":{"id":"torbox"}}`),
		ManagedFingerprint: types.StringValue(managedFingerprintForConfig(json.RawMessage(`{"formatter":{"id":"torbox"}}`), configurationModel{ConfigurationJSON: types.StringValue(`{"formatter":{"id":"torbox"}}`)})),
	}
	if !concurrentChangeDetected(state, json.RawMessage(`{"formatter":{"id":"other"}}`)) {
		t.Fatal("remote changes must block an update based on stale state")
	}
}

func TestImplicitDeleteIsNeverImplemented(t *testing.T) {
	resourceImpl := &configurationResource{}
	response := &resource.DeleteResponse{}
	resourceImpl.Delete(context.Background(), resource.DeleteRequest{}, response)
	if !response.Diagnostics.HasError() {
		t.Fatal("implicit deletion must return a diagnostic")
	}
}

// The catalog modifications and the applied templates are rebuilt from the
// configuration on every write. Their entries must therefore be matched with
// the remote document, otherwise the fields the provider does not manage are
// silently dropped from the document sent to AIOStreams.

func testServiceTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"id":                  types.StringType,
		"enabled":             types.BoolType,
		"credentials_json_wo": types.StringType,
	}
}

func testAddonTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"type":            types.StringType,
		"instance_id":     types.StringType,
		"enabled":         types.BoolType,
		"options_json":    types.StringType,
		"options_json_wo": types.StringType,
		"category":        types.StringType,
	}
}

func testCatalogTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"id":               types.StringType,
		"type":             types.StringType,
		"name":             types.StringType,
		"enabled":          types.BoolType,
		"show_on_home":     types.BoolType,
		"only_on_discover": types.BoolType,
		"only_on_search":   types.BoolType,
		"disable_search":   types.BoolType,
		"addon_name":       types.StringType,
	}
}

func testTemplateTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"id":                types.StringType,
		"version":           types.StringType,
		"url":               types.StringType,
		"dismissed_version": types.StringType,
		"ignored":           types.BoolType,
	}
}

func testPersonaTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"id":              types.StringType,
		"name":            types.StringType,
		"avatar":          types.StringType,
		"variants":        types.ListType{ElemType: types.StringType},
		"trackers":        types.ListType{ElemType: types.StringType},
		"history":         types.StringType,
		"hidden":          types.BoolType,
		"lock_wo":         types.StringType,
		"lock_wo_version": types.Int64Type,
	}
}

// testObjectList builds the list of nested objects the provider expects for
// one of its managed collections.
func testObjectList(attributeTypes map[string]attr.Type, elements ...types.Object) types.List {
	values := make([]attr.Value, 0, len(elements))
	for _, element := range elements {
		values = append(values, element)
	}
	return types.ListValueMust(types.ObjectType{AttrTypes: attributeTypes}, values)
}

func testServiceObject(id types.String) types.Object {
	return types.ObjectValueMust(testServiceTypes(), map[string]attr.Value{
		"id":                  id,
		"enabled":             types.BoolNull(),
		"credentials_json_wo": types.StringNull(),
	})
}

func testAddonObject(kind, instanceID types.String) types.Object {
	return types.ObjectValueMust(testAddonTypes(), map[string]attr.Value{
		"type":            kind,
		"instance_id":     instanceID,
		"enabled":         types.BoolValue(true),
		"options_json":    types.StringNull(),
		"options_json_wo": types.StringNull(),
		"category":        types.StringNull(),
	})
}

func testCatalogObject(id, kind types.String) types.Object {
	return types.ObjectValueMust(testCatalogTypes(), map[string]attr.Value{
		"id":               id,
		"type":             kind,
		"name":             types.StringNull(),
		"enabled":          types.BoolNull(),
		"show_on_home":     types.BoolNull(),
		"only_on_discover": types.BoolNull(),
		"only_on_search":   types.BoolNull(),
		"disable_search":   types.BoolNull(),
		"addon_name":       types.StringNull(),
	})
}

func testTemplateObject(id, version types.String) types.Object {
	return types.ObjectValueMust(testTemplateTypes(), map[string]attr.Value{
		"id":                id,
		"version":           version,
		"url":               types.StringNull(),
		"dismissed_version": types.StringNull(),
		"ignored":           types.BoolNull(),
	})
}

func testPersonaObject(id, name types.String) types.Object {
	return types.ObjectValueMust(testPersonaTypes(), map[string]attr.Value{
		"id":              id,
		"name":            name,
		"avatar":          types.StringNull(),
		"variants":        types.ListNull(types.StringType),
		"trackers":        types.ListNull(types.StringType),
		"history":         types.StringNull(),
		"hidden":          types.BoolNull(),
		"lock_wo":         types.StringNull(),
		"lock_wo_version": types.Int64Null(),
	})
}

func TestDesiredDocumentPreservesUnknownCatalogFields(t *testing.T) {
	catalog := types.ObjectValueMust(testCatalogTypes(), map[string]attr.Value{
		"id":               types.StringValue("cinemeta"),
		"type":             types.StringValue("movie"),
		"name":             types.StringValue("Cinemeta Movies"),
		"enabled":          types.BoolValue(true),
		"show_on_home":     types.BoolNull(),
		"only_on_discover": types.BoolNull(),
		"only_on_search":   types.BoolNull(),
		"disable_search":   types.BoolNull(),
		"addon_name":       types.StringNull(),
	})
	config := configurationModel{Catalogs: testObjectList(testCatalogTypes(), catalog)}
	remote := json.RawMessage(`{"catalogModifications":[{"id":"cinemeta","type":"movie","name":"Cinemeta","shuffle":true,"sort":{"key":"name"}}]}`)

	got, err := desiredDocument(context.Background(), config, remote)
	if err != nil {
		t.Fatal(err)
	}
	document := decodeDocument(t, string(got))
	modifications, ok := document["catalogModifications"].([]any)
	if !ok || len(modifications) != 1 {
		t.Fatalf("the catalog modifications were not written: %#v", document["catalogModifications"])
	}
	entry := modifications[0].(map[string]any)
	if entry["shuffle"] != true {
		t.Fatalf("an unknown remote catalog field was not preserved: %#v", entry)
	}
	if entry["sort"] == nil {
		t.Fatalf("an unknown remote catalog object was not preserved: %#v", entry)
	}
	if entry["name"] != "Cinemeta Movies" {
		t.Fatalf("the configured catalog attribute did not replace the remote one: %#v", entry)
	}
}

func TestDesiredDocumentPreservesUnknownTemplateFields(t *testing.T) {
	template := types.ObjectValueMust(testTemplateTypes(), map[string]attr.Value{
		"id":                types.StringValue("tmdb"),
		"version":           types.StringValue("2.0"),
		"url":               types.StringValue("https://example.test/tmdb"),
		"dismissed_version": types.StringNull(),
		"ignored":           types.BoolNull(),
	})
	config := configurationModel{Templates: testObjectList(testTemplateTypes(), template)}
	remote := json.RawMessage(`{"appliedTemplates":[{"id":"tmdb","version":"1.0","url":"https://old.test/tmdb","dismissed":true}]}`)

	got, err := desiredDocument(context.Background(), config, remote)
	if err != nil {
		t.Fatal(err)
	}
	document := decodeDocument(t, string(got))
	templates, ok := document["appliedTemplates"].([]any)
	if !ok || len(templates) != 1 {
		t.Fatalf("the applied templates were not written: %#v", document["appliedTemplates"])
	}
	entry := templates[0].(map[string]any)
	if entry["dismissed"] != true {
		t.Fatalf("an unknown remote template field was not preserved: %#v", entry)
	}
	if entry["version"] != "2.0" {
		t.Fatalf("the configured template version did not replace the remote one: %#v", entry)
	}
	if entry["url"] != "https://example.test/tmdb" {
		t.Fatalf("the configured template URL did not replace the remote one: %#v", entry)
	}
}

func TestDesiredDocumentMatchesACatalogOnItsIDAndItsType(t *testing.T) {
	config := configurationModel{Catalogs: testObjectList(testCatalogTypes(), testCatalogObject(types.StringValue("cinemeta"), types.StringValue("movie")))}
	remote := json.RawMessage(`{"catalogModifications":[{"id":"cinemeta","type":"series","shuffle":false},{"id":"cinemeta","type":"movie","shuffle":true}]}`)

	got, err := desiredDocument(context.Background(), config, remote)
	if err != nil {
		t.Fatal(err)
	}
	document := decodeDocument(t, string(got))
	modifications, ok := document["catalogModifications"].([]any)
	if !ok || len(modifications) != 1 {
		t.Fatalf("only the declared catalog must remain: %#v", document["catalogModifications"])
	}
	entry := modifications[0].(map[string]any)
	if entry["type"] != "movie" {
		t.Fatalf("the declared catalog was not written: %#v", entry)
	}
	if entry["shuffle"] != true {
		t.Fatalf("the remote catalog of another type was merged: %#v", entry)
	}
}

func TestDesiredDocumentRemovesTheEntriesMissingFromTheConfiguration(t *testing.T) {
	config := configurationModel{
		Catalogs:  testObjectList(testCatalogTypes(), testCatalogObject(types.StringValue("cinemeta"), types.StringValue("movie"))),
		Templates: testObjectList(testTemplateTypes(), testTemplateObject(types.StringValue("tmdb"), types.StringValue("2.0"))),
	}
	remote := json.RawMessage(`{"catalogModifications":[{"id":"cinemeta","type":"movie"},{"id":"removed","type":"movie"}],"appliedTemplates":[{"id":"tmdb","version":"2.0"},{"id":"removed","version":"1.0"}]}`)

	got, err := desiredDocument(context.Background(), config, remote)
	if err != nil {
		t.Fatal(err)
	}
	document := decodeDocument(t, string(got))
	modifications := document["catalogModifications"].([]any)
	if len(modifications) != 1 {
		t.Fatalf("the catalog missing from the configuration must be removed: %#v", modifications)
	}
	templates := document["appliedTemplates"].([]any)
	if len(templates) != 1 {
		t.Fatalf("the template missing from the configuration must be removed: %#v", templates)
	}
}

func TestDesiredDocumentRejectsEmptyRequiredValues(t *testing.T) {
	cases := []struct {
		name   string
		field  string
		config configurationModel
	}{
		{
			name:   "an empty service identifier",
			field:  "services.id",
			config: configurationModel{Services: testObjectList(testServiceTypes(), testServiceObject(types.StringValue("")))},
		},
		{
			name:   "a blank service identifier",
			field:  "services.id",
			config: configurationModel{Services: testObjectList(testServiceTypes(), testServiceObject(types.StringValue("   ")))},
		},
		{
			name:   "an empty addon instance identifier",
			field:  "addons.instance_id",
			config: configurationModel{Addons: testObjectList(testAddonTypes(), testAddonObject(types.StringValue("tmdb-addon"), types.StringValue("")))},
		},
		{
			name:   "an empty addon type",
			field:  "addons.type",
			config: configurationModel{Addons: testObjectList(testAddonTypes(), testAddonObject(types.StringValue(""), types.StringValue("smadja-tmdb")))},
		},
		{
			name:   "an empty catalog identifier",
			field:  "catalogs.id",
			config: configurationModel{Catalogs: testObjectList(testCatalogTypes(), testCatalogObject(types.StringValue(""), types.StringValue("movie")))},
		},
		{
			name:   "an empty catalog type",
			field:  "catalogs.type",
			config: configurationModel{Catalogs: testObjectList(testCatalogTypes(), testCatalogObject(types.StringValue("cinemeta"), types.StringValue("")))},
		},
		{
			name:   "an empty template identifier",
			field:  "templates.id",
			config: configurationModel{Templates: testObjectList(testTemplateTypes(), testTemplateObject(types.StringValue(""), types.StringValue("2.0")))},
		},
		{
			name:   "an empty template version",
			field:  "templates.version",
			config: configurationModel{Templates: testObjectList(testTemplateTypes(), testTemplateObject(types.StringValue("tmdb"), types.StringValue("")))},
		},
		{
			name:   "an empty persona identifier",
			field:  "personas.id",
			config: configurationModel{Personas: testObjectList(testPersonaTypes(), testPersonaObject(types.StringValue(""), types.StringValue("Paul")))},
		},
		{
			name:   "an empty persona name",
			field:  "personas.name",
			config: configurationModel{Personas: testObjectList(testPersonaTypes(), testPersonaObject(types.StringValue("paul"), types.StringValue("")))},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := desiredDocument(context.Background(), testCase.config, nil)
			if err == nil {
				t.Fatalf("an empty %s must stop the write", testCase.field)
			}
			if !strings.Contains(err.Error(), testCase.field) {
				t.Fatalf("the diagnostic must name %s, got %v", testCase.field, err)
			}
			if got != nil {
				t.Fatalf("no document must be sent to the server: %s", got)
			}
		})
	}
}

func TestProductionCodeDoesNotWriteAPlaceholderIdentifier(t *testing.T) {
	source, err := os.ReadFile("document.go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(source), "<missing>") {
		t.Fatal("the placeholder identifier must not exist in the production code")
	}
}
