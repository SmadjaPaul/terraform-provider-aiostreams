package provider

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	fwprovider "github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	resourceschema "github.com/hashicorp/terraform-plugin-framework/resource/schema"
)

// attribute is the part of a schema attribute the documentation checks need.
type attribute interface {
	IsSensitive() bool
	IsWriteOnly() bool
}

// registeredType is a resource or a data source registered by the provider,
// with the schema the Registry has to document.
type registeredType struct {
	typeName   string
	attributes map[string]attribute
}

// repositoryRoot returns the root of the repository, computed from the
// location of this file, so the checks never depend on the working directory
// of the test binary.
func repositoryRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate the test source file")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

// attributesOf converts a schema attribute map to the interface the checks use.
func attributesOf[A attribute](attributes map[string]A) map[string]attribute {
	converted := make(map[string]attribute, len(attributes))
	for name, value := range attributes {
		converted[name] = value
	}
	return converted
}

// registeredTypes returns the provider type name and every registered
// resource and data source with its schema. The provider is the only source
// of truth: a type is covered as soon as it is registered.
func registeredTypes(t *testing.T) (string, []registeredType, []registeredType) {
	t.Helper()
	ctx := context.Background()
	p := New("test")()
	var metadata fwprovider.MetadataResponse
	p.Metadata(ctx, fwprovider.MetadataRequest{}, &metadata)
	if metadata.TypeName == "" {
		t.Fatal("the provider has no type name")
	}
	var resources, dataSources []registeredType
	for _, newResource := range p.Resources(ctx) {
		impl := newResource()
		var typeMetadata resource.MetadataResponse
		impl.Metadata(ctx, resource.MetadataRequest{ProviderTypeName: metadata.TypeName}, &typeMetadata)
		var schemaResponse resource.SchemaResponse
		impl.Schema(ctx, resource.SchemaRequest{}, &schemaResponse)
		resources = append(resources, registeredType{typeMetadata.TypeName, attributesOf(schemaResponse.Schema.Attributes)})
	}
	for _, newDataSource := range p.DataSources(ctx) {
		impl := newDataSource()
		var typeMetadata datasource.MetadataResponse
		impl.Metadata(ctx, datasource.MetadataRequest{ProviderTypeName: metadata.TypeName}, &typeMetadata)
		var schemaResponse datasource.SchemaResponse
		impl.Schema(ctx, datasource.SchemaRequest{}, &schemaResponse)
		dataSources = append(dataSources, registeredType{typeMetadata.TypeName, attributesOf(schemaResponse.Schema.Attributes)})
	}
	return metadata.TypeName, resources, dataSources
}

// readFile returns the content of a file and fails when it is missing or empty.
func readFile(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%s is missing: %v", path, err)
	}
	if strings.TrimSpace(string(content)) == "" {
		t.Fatalf("%s is empty", path)
	}
	return string(content)
}

// requireFileContains fails when a file does not contain the expected snippet.
func requireFileContains(t *testing.T, path, snippet, kind string) {
	t.Helper()
	if !strings.Contains(readFile(t, path), snippet) {
		t.Fatalf("%s %s does not contain %q", kind, path, snippet)
	}
}

// attributeAssignments returns the values assigned to the named attribute in
// an example.
func attributeAssignments(content, name string) []string {
	pattern := regexp.MustCompile(`(?m)^[\t ]*` + regexp.QuoteMeta(name) + `[\t ]*=[\t ]*(.+)$`)
	var values []string
	for _, match := range pattern.FindAllStringSubmatch(content, -1) {
		values = append(values, strings.TrimSpace(match[1]))
	}
	return values
}

// secretAttributes returns the names of the attributes that carry a secret,
// including the ones nested inside a list or a single nested object.
func secretAttributes(attributes map[string]attribute) []string {
	var names []string
	for name, value := range attributes {
		if value.IsWriteOnly() || value.IsSensitive() {
			names = append(names, name)
		}
		var nested map[string]attribute
		switch typed := value.(type) {
		case resourceschema.ListNestedAttribute:
			nested = attributesOf(typed.NestedObject.Attributes)
		case resourceschema.SingleNestedAttribute:
			nested = attributesOf(typed.Attributes)
		}
		for nestedName, nestedValue := range nested {
			if nestedValue.IsWriteOnly() || nestedValue.IsSensitive() {
				names = append(names, nestedName)
			}
		}
	}
	return names
}

// Every registered resource must ship its registry documentation page and its
// example. A resource without one of them is unusable from the Registry, and
// nothing else in the build would notice, so the coverage is proved here.
func TestRegisteredResourcesHaveADocumentationPageAndAnExample(t *testing.T) {
	root := repositoryRoot(t)
	providerName, resources, _ := registeredTypes(t)
	if len(resources) == 0 {
		t.Fatal("the provider registers no resource")
	}
	for _, registered := range resources {
		t.Run(registered.typeName, func(t *testing.T) {
			// The Registry strips the provider prefix: aiostreams_configuration
			// is documented in docs/resources/configuration.md.
			page := filepath.Join(root, "docs", "resources", strings.TrimPrefix(registered.typeName, providerName+"_")+".md")
			example := filepath.Join(root, "examples", "resources", registered.typeName, "resource.tf")
			requireFileContains(t, page, registered.typeName, "documentation page")
			requireFileContains(t, example, "resource \""+registered.typeName+"\"", "example")

			// Every top-level attribute of the schema must be described on
			// the page, and the page must document the import by UUID and the
			// refusal of the destruction.
			content := readFile(t, page)
			for name := range registered.attributes {
				if !strings.Contains(content, "`"+name+"`") {
					t.Errorf("documentation page %s does not describe the %q attribute", page, name)
				}
			}
			if !strings.Contains(content, "import "+registered.typeName+".") {
				t.Errorf("documentation page %s does not document the import by UUID", page)
			}
			destroy := strings.Index(content, "## Destroy")
			if destroy < 0 || !strings.Contains(content[destroy:], "DELETE") {
				t.Errorf("documentation page %s does not state that the provider never calls DELETE", page)
			}

			// The example must take every secret from a variable.
			exampleContent := readFile(t, example)
			for _, name := range secretAttributes(registered.attributes) {
				for _, value := range attributeAssignments(exampleContent, name) {
					if !strings.Contains(value, "var.") {
						t.Errorf("example %s sets the secret %q attribute with a literal value", example, name)
					}
				}
			}
		})
	}
}

// The data sources get the same coverage: a documented data source without an
// example is only half usable from the Registry. The provider registers none
// yet, so the loop stays empty until one is added.
func TestRegisteredDataSourcesHaveADocumentationPageAndAnExample(t *testing.T) {
	root := repositoryRoot(t)
	providerName, _, dataSources := registeredTypes(t)
	for _, registered := range dataSources {
		t.Run(registered.typeName, func(t *testing.T) {
			page := filepath.Join(root, "docs", "data-sources", strings.TrimPrefix(registered.typeName, providerName+"_")+".md")
			requireFileContains(t, page, registered.typeName, "documentation page")
			requireFileContains(t,
				filepath.Join(root, "examples", "data-sources", registered.typeName, "data-source.tf"),
				"data \""+registered.typeName+"\"", "example")
			content := readFile(t, page)
			for name := range registered.attributes {
				if !strings.Contains(content, "`"+name+"`") {
					t.Errorf("documentation page %s does not describe the %q attribute", page, name)
				}
			}
		})
	}
}

// The index page is the entry point of the Registry: it must list the
// environment variables read by Configure, the provider schema and the
// resources the provider registers.
func TestProviderIndexDocumentsTheConfigurationSurface(t *testing.T) {
	root := repositoryRoot(t)
	index := filepath.Join(root, "docs", "index.md")
	source, err := os.ReadFile(filepath.Join(root, "internal", "provider", "provider.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, match := range regexp.MustCompile(`os\.Getenv\("([A-Z][A-Z0-9_]*)"`).FindAllStringSubmatch(string(source), -1) {
		requireFileContains(t, index, match[1], "provider index")
	}
	p := New("test")()
	var schemaResponse fwprovider.SchemaResponse
	p.Schema(context.Background(), fwprovider.SchemaRequest{}, &schemaResponse)
	for name := range schemaResponse.Schema.Attributes {
		requireFileContains(t, index, "`"+name+"`", "provider index")
	}
	_, resources, _ := registeredTypes(t)
	for _, registered := range resources {
		requireFileContains(t, index, registered.typeName, "provider index")
	}
}
