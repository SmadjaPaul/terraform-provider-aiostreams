package provider

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// An import only carries the UUID: the state never restores the write-only
// password, and Read uses the process environment. The import warning must
// therefore name AIOSTREAMS_PASSWORD, otherwise an operator who sets
// password_wo still gets "Missing AIOStreams read credential" at the refresh.
func TestImportStateWarnsAboutTheReadCredentialVariable(t *testing.T) {
	ctx := context.Background()
	resourceSchema := testConfigurationSchema(t)
	implementation, ok := NewConfigurationResource().(resource.ResourceWithImportState)
	if !ok {
		t.Fatal("the configuration resource cannot be imported")
	}
	response := &resource.ImportStateResponse{State: testEmptyState(t, ctx, resourceSchema)}
	implementation.ImportState(ctx, resource.ImportStateRequest{ID: "8f1c2b6e-1d4a-4f7b-9c0e-2a5d3f6b8e11"}, response)
	if response.Diagnostics.HasError() {
		t.Fatalf("the import failed: %v", response.Diagnostics)
	}
	warnings := response.Diagnostics.Warnings()
	if len(warnings) == 0 {
		t.Fatal("the import produced no warning about the credentials")
	}
	var text strings.Builder
	for _, warning := range warnings {
		text.WriteString(warning.Summary())
		text.WriteString(" ")
		text.WriteString(warning.Detail())
		text.WriteString("\n")
	}
	if !strings.Contains(text.String(), "AIOSTREAMS_PASSWORD") {
		t.Fatalf("the import warning does not name AIOSTREAMS_PASSWORD: %s", text.String())
	}
	var uuid types.String
	if diags := response.State.GetAttribute(ctx, path.Root("uuid"), &uuid); diags.HasError() {
		t.Fatalf("cannot read the imported identifier: %v", diags)
	}
	if uuid.ValueString() != "8f1c2b6e-1d4a-4f7b-9c0e-2a5d3f6b8e11" {
		t.Fatalf("the import did not keep the identifier: %q", uuid.ValueString())
	}
}

// The Import section of the documentation is what an operator follows after an
// import. It must name the read credential variable, the same way the warning
// does.
func TestImportDocumentationNamesTheReadCredentialVariable(t *testing.T) {
	root := repositoryRoot(t)
	page := readFile(t, filepath.Join(root, "docs", "resources", "configuration.md"))
	_, after, found := strings.Cut(page, "## Import")
	if !found {
		t.Fatal("the configuration documentation has no Import section")
	}
	section := after
	if end := strings.Index(section, "\n## "); end >= 0 {
		section = section[:end]
	}
	if !strings.Contains(section, "AIOSTREAMS_PASSWORD") {
		t.Fatalf("the Import section does not name AIOSTREAMS_PASSWORD: %s", section)
	}
}
