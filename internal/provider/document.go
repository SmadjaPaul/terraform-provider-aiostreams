package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

func desiredDocument(ctx context.Context, config configurationModel, remote json.RawMessage) (json.RawMessage, error) {
	return desiredDocumentForUpdate(ctx, config, remote, nil)
}

// desiredDocumentForUpdate applies write-only PINs only for an initial write
// or an explicit version change. AIOStreams stores the PIN as a bcrypt hash;
// once the user changes it, later Terraform updates must preserve the remote
// hash instead of restoring the bootstrap PIN.
func desiredDocumentForUpdate(ctx context.Context, config configurationModel, remote json.RawMessage, previous *configurationModel) (json.RawMessage, error) {
	base := map[string]any{}
	if len(remote) > 0 {
		if err := json.Unmarshal(remote, &base); err != nil || base == nil {
			return nil, errors.New("remote UserData must be a JSON object")
		}
	}

	for name, value := range map[string]types.String{
		"configuration_json": config.ConfigurationJSON,
		"filters_json":       config.FiltersJSON,
		"preferences_json":   config.PreferencesJSON,
	} {
		if value.IsNull() || value.IsUnknown() || strings.TrimSpace(value.ValueString()) == "" {
			continue
		}
		overlay, err := objectString(value.ValueString(), name, true)
		if err != nil {
			return nil, err
		}
		mergeObject(base, overlay)
		if name == "configuration_json" {
			clearNativeCatalogBoundary(base, overlay)
		}
	}

	if values, present, err := stringList(ctx, config.PreferredLanguages); err != nil {
		return nil, err
	} else if present {
		base["preferredLanguages"] = values
	}
	if values, present, err := stringList(ctx, config.PreferredSubtitles); err != nil {
		return nil, err
	} else if present {
		base["preferredSubtitles"] = values
	}

	if !config.SecretsJSONWO.IsNull() && !config.SecretsJSONWO.IsUnknown() && strings.TrimSpace(config.SecretsJSONWO.ValueString()) != "" {
		overlay, err := objectString(config.SecretsJSONWO.ValueString(), "secrets_json_wo", false)
		if err != nil {
			return nil, err
		}
		mergeObject(base, overlay)
	}

	if present := !config.Services.IsNull() && !config.Services.IsUnknown(); present {
		var models []serviceModel
		if diags := config.Services.ElementsAs(ctx, &models, false); diags.HasError() {
			return nil, errors.New("invalid services")
		}
		items := []any{}
		for _, model := range models {
			identifier, err := requiredString(model.ID, "services.id")
			if err != nil {
				return nil, err
			}
			item := map[string]any{"id": identifier}
			if !model.Enabled.IsNull() && !model.Enabled.IsUnknown() {
				item["enabled"] = model.Enabled.ValueBool()
			}
			credentials, err := objectStringOptional(model.Credentials, "services.credentials_json_wo")
			if err != nil {
				return nil, err
			}
			if credentials != nil {
				item["credentials"] = credentials
			} else if existing := findObjectByString(base["services"], "id", identifier); existing != nil {
				item["credentials"] = existing["credentials"]
			} else {
				item["credentials"] = map[string]any{}
			}
			if existing := findObjectByString(base["services"], "id", identifier); existing != nil {
				merged := cloneObject(existing)
				mergeObject(merged, item)
				item = merged
			}
			items = append(items, item)
		}
		base["services"] = items
	}

	if present := !config.Addons.IsNull() && !config.Addons.IsUnknown(); present {
		var models []addonModel
		if diags := config.Addons.ElementsAs(ctx, &models, false); diags.HasError() {
			return nil, errors.New("invalid addons")
		}
		items := []any{}
		for _, model := range models {
			instanceID, err := requiredString(model.InstanceID, "addons.instance_id")
			if err != nil {
				return nil, err
			}
			typeName, err := requiredString(model.Type, "addons.type")
			if err != nil {
				return nil, err
			}
			item := map[string]any{"type": typeName, "instanceId": instanceID, "enabled": model.Enabled.ValueBool()}
			if !model.Category.IsNull() && !model.Category.IsUnknown() {
				item["category"] = model.Category.ValueString()
			}
			if existing := findObjectByString(base["presets"], "instanceId", instanceID); existing != nil {
				item = cloneObject(existing)
				item["type"], item["instanceId"], item["enabled"] = typeName, instanceID, model.Enabled.ValueBool()
				if !model.Category.IsNull() && !model.Category.IsUnknown() {
					item["category"] = model.Category.ValueString()
				}
			}
			options := map[string]any{}
			if existing, ok := item["options"].(map[string]any); ok {
				options = cloneObject(existing)
			}
			if !model.Options.IsNull() && !model.Options.IsUnknown() && strings.TrimSpace(model.Options.ValueString()) != "" {
				overlay, err := objectString(model.Options.ValueString(), "addons.options_json", true)
				if err != nil {
					return nil, err
				}
				mergeObject(options, overlay)
			}
			if !model.OptionsWO.IsNull() && !model.OptionsWO.IsUnknown() && strings.TrimSpace(model.OptionsWO.ValueString()) != "" {
				overlay, err := objectString(model.OptionsWO.ValueString(), "addons.options_json_wo", false)
				if err != nil {
					return nil, err
				}
				mergeObject(options, overlay)
			}
			item["options"] = options
			items = append(items, item)
		}
		base["presets"] = items
	}

	if present := !config.Catalogs.IsNull() && !config.Catalogs.IsUnknown(); present {
		var models []catalogModel
		if diags := config.Catalogs.ElementsAs(ctx, &models, false); diags.HasError() {
			return nil, errors.New("invalid catalogs")
		}
		items := make([]any, 0, len(models))
		for _, model := range models {
			identifier, err := requiredString(model.ID, "catalogs.id")
			if err != nil {
				return nil, err
			}
			kind, err := requiredString(model.Type, "catalogs.type")
			if err != nil {
				return nil, err
			}
			item := map[string]any{"id": identifier, "type": kind}
			for key, value := range map[string]types.String{"name": model.Name, "addonName": model.AddonName} {
				if !value.IsNull() && !value.IsUnknown() {
					item[key] = value.ValueString()
				}
			}
			for key, value := range map[string]types.Bool{"enabled": model.Enabled, "showOnHome": model.ShowOnHome, "onlyOnDiscover": model.OnlyOnDiscover, "onlyOnSearch": model.OnlyOnSearch, "disableSearch": model.DisableSearch} {
				if !value.IsNull() && !value.IsUnknown() {
					item[key] = value.ValueBool()
				}
			}
			// A catalog is identified by its id and its type. The remote entry
			// holds fields the provider does not manage, for example
			// "shuffle": they are preserved as long as the same catalog is
			// declared in the configuration.
			if existing := findObjectByStringPair(base["catalogModifications"], "id", identifier, "type", kind); existing != nil {
				merged := cloneObject(existing)
				mergeObject(merged, item)
				item = merged
			}
			items = append(items, item)
		}
		base["catalogModifications"] = items
	}

	if present := !config.Templates.IsNull() && !config.Templates.IsUnknown(); present {
		var models []templateModel
		if diags := config.Templates.ElementsAs(ctx, &models, false); diags.HasError() {
			return nil, errors.New("invalid templates")
		}
		items := make([]any, 0, len(models))
		for _, model := range models {
			identifier, err := requiredString(model.ID, "templates.id")
			if err != nil {
				return nil, err
			}
			version, err := requiredString(model.Version, "templates.version")
			if err != nil {
				return nil, err
			}
			item := map[string]any{"id": identifier, "version": version}
			for key, value := range map[string]types.String{"url": model.URL, "dismissedVersion": model.DismissedVersion} {
				if !value.IsNull() && !value.IsUnknown() {
					item[key] = value.ValueString()
				}
			}
			if !model.Ignored.IsNull() && !model.Ignored.IsUnknown() {
				item["ignored"] = model.Ignored.ValueBool()
			}
			// A template is identified by its id. The remote entry holds fields
			// the provider does not manage, for example "dismissed": they are
			// preserved as long as the same template is declared in the
			// configuration.
			if existing := findObjectByString(base["appliedTemplates"], "id", identifier); existing != nil {
				merged := cloneObject(existing)
				mergeObject(merged, item)
				item = merged
			}
			items = append(items, item)
		}
		base["appliedTemplates"] = items
	}

	if !config.Primary.IsNull() && !config.Primary.IsUnknown() {
		model, err := profileFromObject(config.Primary)
		if err != nil {
			return nil, err
		}
		if err := validateLockConfiguration(model, "primary_profile"); err != nil {
			return nil, err
		}
		jellyfin := ensureObject(base, "jellyfin")
		primary := ensureObject(jellyfin, "primary")
		applyProfile(primary, model, false, ctx, shouldApplyLock(model, previousPrimary(previous)))
		jellyfin["primary"] = primary
		base["jellyfin"] = jellyfin
	}

	if present := !config.Personas.IsNull() && !config.Personas.IsUnknown(); present {
		var models []profileModel
		if diags := config.Personas.ElementsAs(ctx, &models, false); diags.HasError() {
			return nil, errors.New("invalid personas")
		}
		jellyfin := ensureObject(base, "jellyfin")
		items := make([]any, 0, len(models))
		for _, model := range models {
			if err := validateLockConfiguration(model, "personas"); err != nil {
				return nil, err
			}
			identifier, err := requiredString(model.ID, "personas.id")
			if err != nil {
				return nil, err
			}
			name, err := requiredString(model.Name, "personas.name")
			if err != nil {
				return nil, err
			}
			item := map[string]any{"id": identifier, "name": name}
			var existing map[string]any
			if found := findObjectByString(jellyfin["personas"], "id", model.ID.ValueString()); found != nil {
				existing = found
				item = cloneObject(existing)
			}
			applyProfile(item, model, true, ctx, shouldApplyLock(model, previousPersona(previous, model.ID.ValueString())))
			items = append(items, item)
		}
		jellyfin["personas"] = items
		base["jellyfin"] = jellyfin
	}

	result, err := json.Marshal(base)
	if err != nil {
		return nil, fmt.Errorf("marshal UserData: %w", err)
	}
	return result, nil
}

// A native family document owns its preset list. When that document does not
// declare catalogModifications, an older HCL catalogs overlay must not survive
// the transition as a stale, provider-managed field. Other remote fields stay
// untouched so unknown UserData remains losslessly preserved.
func clearNativeCatalogBoundary(base, overlay map[string]any) {
	if _, hasPresets := overlay["presets"]; !hasPresets {
		return
	}
	if _, hasCatalogModifications := overlay["catalogModifications"]; !hasCatalogModifications {
		delete(base, "catalogModifications")
	}
}

func profileFromObject(value types.Object) (profileModel, error) {
	attrs := value.Attributes()
	getString := func(name string) types.String {
		if item, ok := attrs[name].(types.String); ok {
			return item
		}
		return types.StringNull()
	}
	getBool := func(name string) types.Bool {
		if item, ok := attrs[name].(types.Bool); ok {
			return item
		}
		return types.BoolNull()
	}
	getInt64 := func(name string) types.Int64 {
		if item, ok := attrs[name].(types.Int64); ok {
			return item
		}
		return types.Int64Null()
	}
	getList := func(name string) types.List {
		if item, ok := attrs[name].(types.List); ok {
			return item
		}
		return types.ListNull(types.StringType)
	}
	return profileModel{
		ID:            getString("id"),
		Name:          getString("name"),
		Avatar:        getString("avatar"),
		Variants:      getList("variants"),
		Trackers:      getList("trackers"),
		History:       getString("history"),
		Hidden:        getBool("hidden"),
		LockWO:        getString("lock_wo"),
		LockWOVersion: getInt64("lock_wo_version"),
	}, nil
}

func applyProfile(target map[string]any, model profileModel, persona bool, ctx context.Context, applyLock bool) {
	for key, value := range map[string]types.String{"name": model.Name, "avatar": model.Avatar, "history": model.History} {
		if !value.IsNull() && !value.IsUnknown() && (!persona || key != "history" || value.ValueString() != "") {
			target[key] = value.ValueString()
		}
	}
	for key, value := range map[string]types.Bool{"hidden": model.Hidden} {
		if !value.IsNull() && !value.IsUnknown() {
			target[key] = value.ValueBool()
		}
	}
	for key, value := range map[string]types.List{"variants": model.Variants, "trackers": model.Trackers} {
		if values, present, err := stringList(ctx, value); err == nil && present {
			target[key] = values
		}
	}
	if applyLock && !model.LockWO.IsNull() && !model.LockWO.IsUnknown() && model.LockWO.ValueString() != "" {
		target["lock"] = model.LockWO.ValueString()
	}
}

func previousPrimary(previous *configurationModel) *profileModel {
	if previous == nil || previous.Primary.IsNull() || previous.Primary.IsUnknown() {
		return nil
	}
	model, err := profileFromObject(previous.Primary)
	if err != nil {
		return nil
	}
	return &model
}

func previousPersona(previous *configurationModel, id string) *profileModel {
	if previous == nil || previous.Personas.IsNull() || previous.Personas.IsUnknown() {
		return nil
	}
	var models []profileModel
	if diags := previous.Personas.ElementsAs(context.Background(), &models, false); diags.HasError() {
		return nil
	}
	for i := range models {
		if !models[i].ID.IsNull() && models[i].ID.ValueString() == id {
			return &models[i]
		}
	}
	return nil
}

func shouldApplyLock(model profileModel, previous *profileModel) bool {
	if model.LockWO.IsNull() || model.LockWO.IsUnknown() || strings.TrimSpace(model.LockWO.ValueString()) == "" {
		return false
	}
	if model.LockWOVersion.IsNull() || model.LockWOVersion.IsUnknown() {
		return true
	}
	if previous == nil || previous.LockWOVersion.IsNull() || previous.LockWOVersion.IsUnknown() {
		return true
	}
	return model.LockWOVersion.ValueInt64() != previous.LockWOVersion.ValueInt64()
}

func validateLockConfiguration(model profileModel, name string) error {
	if model.LockWO.IsNull() || model.LockWO.IsUnknown() || strings.TrimSpace(model.LockWO.ValueString()) == "" {
		return nil
	}
	if model.LockWOVersion.IsNull() || model.LockWOVersion.IsUnknown() {
		return fmt.Errorf("%s.lock_wo requires lock_wo_version; increment the version for an intentional PIN initialization or rotation", name)
	}
	return nil
}

func objectString(value, name string, rejectSecrets bool) (map[string]any, error) {
	var object map[string]any
	if err := json.Unmarshal([]byte(value), &object); err != nil || object == nil {
		return nil, fmt.Errorf("%s must be a JSON object", name)
	}
	if rejectSecrets && containsSecretKey(object) {
		return nil, fmt.Errorf("%s contains a secret-shaped field; use a write-only attribute", name)
	}
	return object, nil
}

func objectStringOptional(value types.String, name string) (map[string]any, error) {
	if value.IsNull() || value.IsUnknown() || strings.TrimSpace(value.ValueString()) == "" {
		return nil, nil
	}
	return objectString(value.ValueString(), name, false)
}

func containsSecretKey(value any) bool {
	switch typed := value.(type) {
	case map[string]any:
		for key, child := range typed {
			if secretKey(key) || containsSecretKey(child) {
				return true
			}
		}
	case []any:
		for _, child := range typed {
			if containsSecretKey(child) {
				return true
			}
		}
	}
	return false
}

func mergeObject(target, overlay map[string]any) {
	for key, value := range overlay {
		if nested, ok := value.(map[string]any); ok {
			if existing, ok := target[key].(map[string]any); ok {
				mergeObject(existing, nested)
				target[key] = existing
			} else {
				target[key] = cloneObject(nested)
			}
			continue
		}
		target[key] = value
	}
}

func cloneObject(value map[string]any) map[string]any {
	out := make(map[string]any, len(value))
	for key, child := range value {
		if nested, ok := child.(map[string]any); ok {
			out[key] = cloneObject(nested)
		} else if list, ok := child.([]any); ok {
			// A non nil empty slice keeps an empty list empty: a nil slice
			// would be written back as a JSON null instead of an empty array.
			out[key] = append([]any{}, list...)
		} else {
			out[key] = child
		}
	}
	return out
}

func ensureObject(parent map[string]any, key string) map[string]any {
	if value, ok := parent[key].(map[string]any); ok {
		return value
	}
	value := map[string]any{}
	parent[key] = value
	return value
}

func findObjectByString(value any, key, expected string) map[string]any {
	items, ok := value.([]any)
	if !ok {
		return nil
	}
	for _, item := range items {
		object, ok := item.(map[string]any)
		if ok && fmt.Sprint(object[key]) == expected {
			return object
		}
	}
	return nil
}

// findObjectByStringPair matches a list entry on two string fields at once. A
// catalog modification is identified by its id and its type, so both must
// match the same remote entry.
func findObjectByStringPair(value any, firstKey, first, secondKey, second string) map[string]any {
	items, ok := value.([]any)
	if !ok {
		return nil
	}
	for _, item := range items {
		object, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if fmt.Sprint(object[firstKey]) == first && fmt.Sprint(object[secondKey]) == second {
			return object
		}
	}
	return nil
}

// requiredString returns the value of a mandatory attribute. A missing or
// blank value stops the write: the provider must never send a placeholder
// identifier to AIOStreams, the diagnostic names the offending field instead.
func requiredString(value types.String, name string) (string, error) {
	if value.IsNull() || value.IsUnknown() || strings.TrimSpace(value.ValueString()) == "" {
		return "", fmt.Errorf("%s is required and must not be empty", name)
	}
	return value.ValueString(), nil
}

func stringList(ctx context.Context, value types.List) ([]string, bool, error) {
	if value.IsNull() || value.IsUnknown() {
		return nil, false, nil
	}
	var values []types.String
	if diags := value.ElementsAs(ctx, &values, false); diags.HasError() {
		return nil, false, errors.New("string list contains an invalid value")
	}
	result := make([]string, 0, len(values))
	for _, item := range values {
		if item.IsNull() || item.IsUnknown() {
			return nil, false, errors.New("string lists cannot contain null or unknown values")
		}
		result = append(result, item.ValueString())
	}
	return result, true, nil
}
