package admin

import (
	"embed"
	"errors"
	"fmt"
	"strconv"

	"gopkg.in/yaml.v3"
)

//go:embed openapi.yaml
var Files embed.FS

type Parameter struct {
	Name         string
	Kind         string
	Format       string
	RequestField string
	PathParam    string
	QueryParam   string
	NoRequest    bool
}

type TargetKind string

const (
	TargetRequestField TargetKind = "request-field"
	TargetPathParam    TargetKind = "path-param"
	TargetQueryParam   TargetKind = "query-param"
	TargetNone         TargetKind = "none"
)

type Target struct {
	Kind TargetKind
	Name string
}

var errParameterTarget = errors.New("invalid CLI parameter target")

func (p *Parameter) UnmarshalYAML(node *yaml.Node) error {
	var raw struct {
		Name         string  `yaml:"name"`
		Kind         string  `yaml:"kind"`
		Format       string  `yaml:"format"`
		RequestField *string `yaml:"request-field"`
		PathParam    *string `yaml:"path-param"`
		QueryParam   *string `yaml:"query-param"`
	}
	if err := node.Decode(&raw); err != nil {
		return fmt.Errorf("decode CLI parameter: %w", err)
	}
	*p = Parameter{Name: raw.Name, Kind: raw.Kind, Format: raw.Format}
	keys := 0
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, value := node.Content[i].Value, node.Content[i+1]
		null := value.ShortTag() == "!!null"
		switch key {
		case "request-field", "path-param", "query-param":
			keys++
			if !null && value.Value == "" {
				return fmt.Errorf("%w: %s %s is empty", errParameterTarget, raw.Name, key)
			}
			if key == "request-field" {
				p.NoRequest = null
			} else if null {
				return fmt.Errorf("%w: %s %s is null", errParameterTarget, raw.Name, key)
			}
		}
	}
	if keys > 1 {
		return fmt.Errorf("%w: %s has %d target keys", errParameterTarget, raw.Name, keys)
	}
	if raw.RequestField != nil {
		p.RequestField = *raw.RequestField
	}
	if raw.PathParam != nil {
		p.PathParam = *raw.PathParam
	}
	if raw.QueryParam != nil {
		p.QueryParam = *raw.QueryParam
	}
	return nil
}

func (p Parameter) Target() (Target, error) {
	var found []Target
	if p.RequestField != "" {
		found = append(found, Target{TargetRequestField, p.RequestField})
	}
	if p.PathParam != "" {
		found = append(found, Target{TargetPathParam, p.PathParam})
	}
	if p.QueryParam != "" {
		found = append(found, Target{TargetQueryParam, p.QueryParam})
	}
	if p.NoRequest {
		found = append(found, Target{Kind: TargetNone})
	}
	if len(found) != 1 {
		return Target{}, fmt.Errorf("%w: %s has %d targets", errParameterTarget, p.Name, len(found))
	}
	switch {
	case found[0].Kind == TargetPathParam && p.Kind != "positional":
		return Target{}, fmt.Errorf("%w: path parameter %s must be positional", errParameterTarget, p.Name)
	case found[0].Kind == TargetQueryParam && p.Kind != "flag":
		return Target{}, fmt.Errorf("%w: query parameter %s must be a flag", errParameterTarget, p.Name)
	}
	return found[0], nil
}

type Command struct {
	Command    []string    `yaml:"command"`
	Parameters []Parameter `yaml:"parameters"`
}

type ParameterSchema struct {
	Type    string   `yaml:"type"`
	Enum    []string `yaml:"enum"`
	Minimum *int64   `yaml:"minimum"`
	Maximum *int64   `yaml:"maximum"`
}

type RouteParameter struct {
	Name     string          `yaml:"name"`
	In       string          `yaml:"in"`
	Required bool            `yaml:"required"`
	Schema   ParameterSchema `yaml:"schema"`
}

type Operation struct {
	ID          string           `yaml:"operationId"`
	Parameters  []RouteParameter `yaml:"parameters"`
	CLI         Command          `yaml:"x-cli"`
	BrowserOnly bool             `yaml:"x-browser-only"`
	Reasons     []string         `yaml:"x-reason-codes"`
	Responses   map[string]any   `yaml:"responses"`
}

type Document struct {
	Version string                          `yaml:"openapi"`
	Paths   map[string]map[string]Operation `yaml:"paths"`
}

func Read() (Document, error) {
	b, err := Files.ReadFile("openapi.yaml")
	if err != nil {
		return Document{}, fmt.Errorf("read management contract: %w", err)
	}
	var doc Document
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return Document{}, fmt.Errorf("parse management contract: %w", err)
	}
	return doc, nil
}

func ErrorReasons() (map[int][]string, error) {
	b, err := Files.ReadFile("openapi.yaml")
	if err != nil {
		return nil, fmt.Errorf("read management error contract: %w", err)
	}
	var doc struct {
		Components struct {
			Responses map[string]struct {
				Content map[string]struct {
					Schema struct {
						AllOf []struct {
							Properties struct {
								Error struct {
									Properties struct {
										Code struct {
											Enum []string `yaml:"enum"`
										} `yaml:"code"`
									} `yaml:"properties"`
								} `yaml:"error"`
							} `yaml:"properties"`
						} `yaml:"allOf"`
					} `yaml:"schema"`
				} `yaml:"content"`
			} `yaml:"responses"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("parse error reasons: %w", err)
	}
	out := map[int][]string{}
	for statusText, response := range doc.Components.Responses {
		status, err := strconv.Atoi(statusText)
		if err != nil {
			return nil, fmt.Errorf("invalid response status: %w", err)
		}
		for _, part := range response.Content["application/json"].Schema.AllOf {
			out[status] = append(out[status], part.Properties.Error.Properties.Code.Enum...)
		}
	}
	return out, nil
}
