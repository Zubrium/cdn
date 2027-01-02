package main

import (
	"gopkg.in/yaml.v3"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type openAPIDocument struct {
	OpenAPI string `yaml:"openapi"`
	Info    struct {
		Title   string `yaml:"title"`
		Version string `yaml:"version"`
	} `yaml:"info"`
	Security   []map[string][]string  `yaml:"security"`
	Paths      map[string]openAPIPath `yaml:"paths"`
	Components struct {
		SecuritySchemes map[string]openAPISecurityScheme `yaml:"securitySchemes"`
		Schemas         map[string]openAPIBuildSchema    `yaml:"schemas"`
	} `yaml:"components"`
}

type openAPIParameter struct {
	Name     string `yaml:"name"`
	In       string `yaml:"in"`
	Required bool   `yaml:"required"`
	Schema   struct {
		Type      string `yaml:"type"`
		MinLength int    `yaml:"minLength"`
		MaxLength int    `yaml:"maxLength"`
	} `yaml:"schema"`
}

type openAPIBuildSchema struct {
	Type                 string               `yaml:"type"`
	Ref                  string               `yaml:"$ref"`
	Description          string               `yaml:"description"`
	AdditionalProperties bool                 `yaml:"additionalProperties"`
	Required             []string             `yaml:"required"`
	Properties           map[string]yaml.Node `yaml:"properties"`
	AllOf                []openAPIBuildSchema `yaml:"allOf"`
	If                   *openAPIBuildSchema  `yaml:"if"`
	Then                 *openAPIBuildSchema  `yaml:"then"`
	OneOf                []openAPIBuildSchema `yaml:"oneOf"`
	AnyOf                []openAPIBuildSchema `yaml:"anyOf"`
}

type openAPIPath struct {
	Get     *openAPIOperation `yaml:"get"`
	Head    *openAPIOperation `yaml:"head"`
	Post    *openAPIOperation `yaml:"post"`
	Put     *openAPIOperation `yaml:"put"`
	Patch   *openAPIOperation `yaml:"patch"`
	Delete  *openAPIOperation `yaml:"delete"`
	Options *openAPIOperation `yaml:"options"`
}

type openAPIOperation struct {
	OperationID string                 `yaml:"operationId"`
	Description string                 `yaml:"description"`
	Security    *[]map[string][]string `yaml:"security"`
	Parameters  []openAPIParameter     `yaml:"parameters"`
	RequestBody *struct {
		Content map[string]struct {
			Schema openAPIBuildSchema `yaml:"schema"`
		} `yaml:"content"`
	} `yaml:"requestBody"`
	Responses  map[string]yaml.Node `yaml:"responses"`
	CSRF       bool                 `yaml:"x-csrf-required-for-cookie-auth"`
	Origin     bool                 `yaml:"x-origin-required"`
	GroupLevel *struct {
		Group string `yaml:"group"`
		Level int    `yaml:"level"`
	} `yaml:"x-required-group-level"`
	RateLimitOwner            string `yaml:"x-rate-limit-client-ip-owner"`
	RouterClientIPRateLimiter bool   `yaml:"x-router-has-client-ip-rate-limiter"`
	ExternalProxyRequired     bool   `yaml:"x-deployment-requires-external-proxy"`
	ProxyConfigurationOwner   string `yaml:"x-proxy-configuration-owner"`
	ProxyAdmissionPolicyOwner string `yaml:"x-proxy-admission-policy-owner"`
	RegisteredPublicOperation string `yaml:"x-registered-public-operation"`
}

type openAPISecurityScheme struct {
	Type   string `yaml:"type"`
	In     string `yaml:"in"`
	Name   string `yaml:"name"`
	Scheme string `yaml:"scheme"`
}

func TestPublicRouterOpenAPI(t *testing.T) {
	contract := loadOpenAPIContract(t, "router.yaml")
	if contract.OpenAPI != "3.1.0" || !validContractVersion(contract.Info.Version) {
		t.Fatalf("invalid contract version %s / %s", contract.OpenAPI, contract.Info.Version)
	}
	if len(contract.Security) != 0 || len(contract.Paths) != 2 {
		t.Fatalf("unexpected public contract security or paths: %v", contract.Paths)
	}
	expected := map[string][]string{"/": {"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE"}, "/api/locale-preference": {"POST"}}
	for path, methods := range expected {
		item, ok := contract.Paths[path]
		if !ok {
			t.Fatalf("missing public path %s", path)
		}
		ops := item.operations()
		for _, method := range methods {
			op := ops[method]
			if op == nil || op.OperationID == "" || op.Security == nil || len(*op.Security) != 0 || len(op.Responses) == 0 {
				t.Errorf("invalid public operation %s %s", method, path)
			}
		}
		for method, op := range ops {
			if op == nil {
				continue
			}
			found := false
			for _, expectedMethod := range methods {
				if method == expectedMethod {
					found = true
				}
			}
			if !found {
				t.Errorf("unexpected operation %s %s", method, path)
			}
		}
	}
	if _, ok := contract.Components.Schemas["PublicFormSession"]; !ok {
		t.Error("missing public form session schema")
	}
}
func loadOpenAPIContract(t *testing.T, name string) openAPIDocument {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "openspec", "openapi", name))
	if err != nil {
		t.Fatalf("read OpenAPI contract %s: %v", name, err)
	}
	var contract openAPIDocument
	if err := yaml.Unmarshal(data, &contract); err != nil {
		t.Fatalf("parse OpenAPI contract %s: %v", name, err)
	}
	return contract
}

func (path openAPIPath) operations() map[string]*openAPIOperation {
	return map[string]*openAPIOperation{
		"GET": path.Get, "HEAD": path.Head, "POST": path.Post, "PUT": path.Put,
		"PATCH": path.Patch, "DELETE": path.Delete, "OPTIONS": path.Options,
	}
}

func validContractVersion(version string) bool {
	parts := strings.Split(version, ".")
	if len(parts) != 3 {
		return false
	}
	for _, part := range parts {
		if part == "" {
			return false
		}
		for _, digit := range part {
			if digit < '0' || digit > '9' {
				return false
			}
		}
	}
	return true
}
