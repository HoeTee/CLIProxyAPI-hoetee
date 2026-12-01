package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

type composeFile struct {
	Version  string                    `yaml:"version,omitempty"`
	Name     string                    `yaml:"name,omitempty"`
	Services map[string]composeService `yaml:"services"`
	Volumes  map[string]any            `yaml:"volumes,omitempty"`
	Extra    map[string]any            `yaml:",inline"`
}

type composeService struct {
	Image       string            `yaml:"image"`
	PullPolicy  string            `yaml:"pull_policy,omitempty"`
	Build       any               `yaml:"build,omitempty"`
	Volumes     []string          `yaml:"volumes"`
	Environment map[string]string `yaml:"environment"`
	Extra       map[string]any    `yaml:",inline"`
}

func main() {
	image := flag.String("image", "", "image tag bundled for deployment")
	output := flag.String("output", "deploy", "existing output directory")
	flag.Parse()

	if err := render(*image, *output); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func render(image, output string) error {
	if image == "" || strings.ContainsAny(image, " \t\r\n${}") {
		return fmt.Errorf("set -image to the bundled image reference")
	}
	source, errRead := os.ReadFile("docker-compose.yml")
	if errRead != nil {
		return errRead
	}
	var compose composeFile
	if errDecode := yaml.Unmarshal(source, &compose); errDecode != nil {
		return fmt.Errorf("read docker-compose.yml: %w", errDecode)
	}
	service, ok := compose.Services["cli-proxy-api"]
	if !ok {
		return fmt.Errorf("docker-compose.yml has no cli-proxy-api service")
	}

	// Preserve the existing server data directory when replacing the local named volume.
	foundHistory := false
	for i, mount := range service.Volumes {
		if mount == "usage-history:/CLIProxyAPI/data" {
			service.Volumes[i] = "./data:/CLIProxyAPI/data"
			foundHistory = true
		}
	}
	if !foundHistory {
		return fmt.Errorf("docker-compose.yml has no usage-history mount for /CLIProxyAPI/data")
	}
	delete(compose.Volumes, "usage-history")
	service.Build = nil
	service.Image = "${CLI_PROXY_IMAGE:-" + image + "}"
	if service.Environment == nil {
		service.Environment = make(map[string]string)
	}
	service.Environment["CLI_PROXY_IMAGE"] = service.Image
	service.PullPolicy = "never"
	compose.Name = "cliproxyapi"
	compose.Services["cli-proxy-api"] = service
	if errWrite := writeCompose(output, "docker-compose.yaml", compose); errWrite != nil {
		return errWrite
	}

	// Compose v1 uses -p cliproxyapi and the 3.3 schema.
	compose.Version = "3.3"
	compose.Name = ""
	service.PullPolicy = ""
	compose.Services["cli-proxy-api"] = service
	return writeCompose(output, "docker-compose.legacy.yaml", compose)
}

func writeCompose(dir, name string, compose composeFile) error {
	var content bytes.Buffer
	content.WriteString("# Generated from the repository root docker-compose.yml by cmd/render-deploy-compose.\n")
	encoder := yaml.NewEncoder(&content)
	encoder.SetIndent(2)
	if errEncode := encoder.Encode(compose); errEncode != nil {
		return errEncode
	}
	return os.WriteFile(filepath.Join(dir, name), content.Bytes(), 0644)
}
