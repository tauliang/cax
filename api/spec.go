package api

import (
	"context"
	"embed"

	"github.com/getkin/kin-openapi/openapi3"
)

//go:embed public.yaml internal.yaml events.yaml
var files embed.FS

func Load() (*openapi3.T, error) {
	return load("public.yaml")
}

func load(name string) (*openapi3.T, error) {
	data, err := files.ReadFile(name)
	if err != nil {
		return nil, err
	}
	return openapi3.NewLoader().LoadFromData(data)
}

func Validate() error {
	d, err := Load()
	if err != nil {
		return err
	}
	return d.Validate(context.Background())
}
