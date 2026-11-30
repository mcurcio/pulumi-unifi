package contract

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v5"
	"gopkg.in/yaml.v3"
)

// The directories and format files, relative to the repository root.
const (
	ContractDir        = "contract"
	BindingsDir        = "bindings"
	ContractSchemaFile = "contract.schema.json"
	BindingsSchemaFile = "bindings.schema.json"
	ProviderFile       = "provider.yaml"
)

// Load reads and validates contract/ and bindings/ under root (the
// repository root), then checks that every name they use resolves.
func Load(root string) (*Package, error) {
	cdir, bdir := filepath.Join(root, ContractDir), filepath.Join(root, BindingsDir)
	csch, err := compileSchema(filepath.Join(cdir, ContractSchemaFile))
	if err != nil {
		return nil, err
	}
	bsch, err := compileSchema(filepath.Join(bdir, BindingsSchemaFile))
	if err != nil {
		return nil, err
	}
	p := &Package{Modules: map[string]*Module{}, Bindings: map[string]*BindingModule{}}

	p.Provider = &Provider{}
	if err := loadFile(filepath.Join(cdir, ProviderFile), csch, "#/$defs/provider", p.Provider); err != nil {
		return nil, err
	}
	files, err := yamlFiles(cdir)
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		if filepath.Base(f) == ProviderFile {
			continue
		}
		m := &Module{}
		if err := loadFile(f, csch, "#/$defs/module", m); err != nil {
			return nil, err
		}
		if want := m.Module + ".yaml"; filepath.Base(f) != want {
			return nil, fmt.Errorf("%s: module %q belongs in %s", f, m.Module, want)
		}
		p.Modules[m.Module] = m
	}
	if errs := p.resolveFieldsOf(); len(errs) > 0 {
		return nil, fmt.Errorf("contract: %s", strings.Join(errs, "; "))
	}
	if files, err = yamlFiles(bdir); err != nil {
		return nil, err
	}
	for _, f := range files {
		b := &BindingModule{}
		if err := loadFile(f, bsch, "#", b); err != nil {
			return nil, err
		}
		if want := b.Module + ".yaml"; filepath.Base(f) != want {
			return nil, fmt.Errorf("%s: module %q belongs in %s", f, b.Module, want)
		}
		p.Bindings[b.Module] = b
	}
	if errs := p.Check(); len(errs) > 0 {
		return nil, fmt.Errorf("contract: %s", strings.Join(errs, "; "))
	}
	return p, nil
}

func yamlFiles(dir string) ([]string, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.yaml"))
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("%s: no YAML files", dir)
	}
	sort.Strings(files)
	return files, nil
}

type validator struct {
	c    *jsonschema.Compiler
	name string
}

func compileSchema(path string) (*validator, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	c := jsonschema.NewCompiler()
	c.Draft = jsonschema.Draft2020
	name := filepath.Base(path)
	if err := c.AddResource(name, bytes.NewReader(b)); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &validator{c: c, name: name}, nil
}

// loadFile validates a YAML file against the format's definition, then
// decodes it.
func loadFile(path string, v *validator, def string, out any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return decode(path, b, v, def, out)
}

// decode validates YAML bytes against the format's definition, then decodes
// them (unknown keys are an error both ways).
func decode(path string, b []byte, v *validator, def string, out any) error {
	var doc any
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	j, err := json.Marshal(doc)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	var inst any
	if err := json.Unmarshal(j, &inst); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	sch, err := v.c.Compile(v.name + def)
	if err != nil {
		return fmt.Errorf("%s%s: %w", v.name, def, err)
	}
	if err := sch.Validate(inst); err != nil {
		return fmt.Errorf("%s: %v", path, err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(out); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}
