package convert

import (
	"cmp"
	"encoding/csv"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/compose-spec/compose-go/v2/format"
	composeTypes "github.com/compose-spec/compose-go/v2/types"
	"github.com/docker/go-units"
	"go.yaml.in/yaml/v4"

	"kit.getarcane.app"
)

var serviceNameSanitizer = regexp.MustCompile(`[^a-zA-Z0-9_.-]+`)

func Build(commands []RunCommand, opts Options) (*Document, error) {
	services := make(map[string]Service)
	networks := make(map[string]map[string]any)
	volumes := make(map[string]map[string]any)
	var order []string
	var warnings []Warning

	var existing map[string]any
	if err := yaml.Unmarshal(opts.ExistingComposeYAML, &existing); err != nil {
		return nil, NewConversionError("parse existing compose YAML: %v", err)
	}
	if existingServices, ok := existing["services"].(map[string]any); ok {
		for _, name := range slices.Sorted(maps.Keys(existingServices)) {
			if svc, isMap := existingServices[name].(map[string]any); isMap {
				services[name] = svc
				order = append(order, name)
			}
		}
	}

	nextSuffix := make(map[string]int)
	for _, cmd := range commands {
		image, _, _ := strings.Cut(cmd.Image[strings.LastIndex(cmd.Image, "/")+1:], ":")
		image, _, _ = strings.Cut(image, "@")
		base := cmp.Or(
			strings.ToLower(strings.Trim(serviceNameSanitizer.ReplaceAllString(strings.TrimSpace(cmp.Or(cmd.Name, image)), "-"), "-_.")),
			kit.Ternary(cmd.Name == "", "app", ""),
		)
		name := base
		if _, exists := services[name]; exists {
			for i := max(2, nextSuffix[base]); ; i++ {
				name = base + "-" + strconv.Itoa(i)
				if _, taken := services[name]; !taken {
					nextSuffix[base] = i + 1
					break
				}
			}
		}

		service, serviceWarnings, err := mapService(cmd, networks, volumes)
		if err != nil {
			return nil, err
		}
		services[name] = service
		order = append(order, name)
		warnings = append(warnings, serviceWarnings...)
	}

	// Definitions from the existing file win over the external stubs added for
	// converted commands.
	copyExistingDefinitions(networks, existing, "networks")
	copyExistingDefinitions(volumes, existing, "volumes")
	maps.DeleteFunc(existing, func(key string, _ any) bool {
		return key == "services" || key == "networks" || key == "volumes"
	})

	return &Document{
		Services:     services,
		ServiceOrder: order,
		Networks:     networks,
		Volumes:      volumes,
		Sections:     existing,
		Warnings:     warnings,
	}, nil
}

func mapService(cmd RunCommand, networks, volumes map[string]map[string]any) (Service, []Warning, error) {
	service := Service{"image": cmd.Image}
	if cmd.Name != "" {
		service["container_name"] = cmd.Name
	}

	var warnings []Warning
	endpoint := map[string]any{}
	for _, flag := range cmd.Flags {
		switch flag.Name {
		case "ports", "environment", "env_file", "labels", "extra_hosts", "dns", "cap_add", "cap_drop", "devices", "group_add", "security_opt", "expose":
			appendString(service, flag.Name, flag.Value)
		case "volumes":
			appendSlice(service, "volumes", any(flag.Value))
			if err := registerVolume(volumes, flag.Value); err != nil {
				return nil, nil, err
			}
		case "mount":
			volume, mountWarnings, err := mountVolume(flag.Value)
			if err != nil {
				return nil, nil, err
			}
			appendSlice(service, "volumes", any(volume))
			warnings = append(warnings, mountWarnings...)
			if source, _ := volume["source"].(string); volume["type"] == "volume" && source != "" && !strings.Contains(source, "$") {
				volumes[source] = map[string]any{"external": true}
			}
		case "network":
			if flag.Value == "host" || flag.Value == "none" || strings.HasPrefix(flag.Value, "container:") {
				service["network_mode"] = flag.Value
			} else {
				appendString(service, "networks", flag.Value)
				networks[flag.Value] = map[string]any{"external": true}
			}
		case "ipv4_address":
			endpoint["ipv4_address"] = flag.Value
		case "aliases":
			appendSlice(endpoint, "aliases", flag.Value)
		case "hostname", "restart", "working_dir", "user", "platform", "pull_policy", "stop_signal":
			service[flag.Name] = flag.Value
		case "stop_grace_period":
			// docker run --stop-timeout is whole seconds; compose needs a duration.
			if _, err := strconv.ParseInt(flag.Value, 10, 64); err == nil {
				service["stop_grace_period"] = flag.Value + "s"
			} else {
				service["stop_grace_period"] = flag.Value
			}
		case "entrypoint":
			// docker run --entrypoint takes a single executable, not a command line.
			if flag.Value == "" {
				// An explicit empty list clears the image's ENTRYPOINT.
				service["entrypoint"] = []string{}
			} else {
				service["entrypoint"] = []string{strings.ReplaceAll(flag.Value, "$", "$$")}
			}
		case "healthcheck":
			service["healthcheck"] = map[string]any{"test": flag.Value}
		case "memory", "cpus":
			ensureNestedMap(service, "deploy", "resources", "limits")[flag.Name] = flag.Value
		case "ulimits":
			ulimit, err := units.ParseUlimit(flag.Value)
			if err != nil {
				return nil, nil, NewConversionError("invalid ulimit %q: %v", flag.Value, err)
			}
			ensureNestedMap(service, "ulimits")[ulimit.Name] = map[string]any{"soft": ulimit.Soft, "hard": ulimit.Hard}
		case "logging.driver":
			ensureNestedMap(service, "logging")["driver"] = flag.Value
		case "logging.options":
			key, value, ok := strings.Cut(flag.Value, "=")
			if !ok {
				return nil, nil, NewConversionError("invalid log option %q", flag.Value)
			}
			ensureNestedMap(service, "logging", "options")[key] = value
		case "interactive":
			service["stdin_open"] = flag.Value != "false"
		case "tty", "privileged", "init", "read_only", "oom_kill_disable":
			service[flag.Name] = flag.Value != "false"
		case "gpus":
			if flag.Value == "all" {
				service["gpus"] = "all"
				continue
			}
			request, err := gpuRequest(flag.Value)
			if err != nil {
				return nil, nil, err
			}
			appendSlice(service, "gpus", any(request))
		case "rm":
			if flag.Value != "false" {
				warnings = append(warnings, Warning{Message: "ignored Docker flag without a compose mapping: rm"})
			}
		case "detach", "name":
		case "ignored":
			warnings = append(warnings, Warning{Message: "ignored unsupported Docker flag " + flag.Value})
		default:
			warnings = append(warnings, Warning{Message: "ignored Docker flag without a compose mapping: " + flag.Name})
		}
	}

	warnings = append(warnings, applyServiceEndpoint(service, endpoint)...)

	if len(cmd.Command) > 0 {
		// Compose interpolates dollar references even in list-form commands.
		args := make([]string, len(cmd.Command))
		for i, arg := range cmd.Command {
			args[i] = strings.ReplaceAll(arg, "$", "$$")
		}
		service["command"] = args
	}

	return service, warnings, nil
}

// applyServiceEndpoint attaches --ip/--network-alias settings to the first user-defined network.
func applyServiceEndpoint(service Service, endpoint map[string]any) []Warning {
	if len(endpoint) == 0 {
		return nil
	}
	names, _ := service["networks"].([]string)
	if len(names) == 0 {
		return []Warning{{Message: "ignored --ip/--network-alias without a user-defined --network"}}
	}
	networkMap := make(map[string]any, len(names))
	for _, network := range names {
		networkMap[network] = map[string]any{}
	}
	networkMap[names[0]] = endpoint
	service["networks"] = networkMap
	return nil
}

func appendSlice[T any](target map[string]any, key string, value T) {
	values, _ := target[key].([]T)
	target[key] = append(values, value)
}

func appendString(service Service, key, value string) {
	if value == "" {
		return
	}
	appendSlice(service, key, value)
}

func copyExistingDefinitions(dst map[string]map[string]any, existing map[string]any, key string) {
	section, _ := existing[key].(map[string]any)
	for name, definition := range section {
		dst[name], _ = definition.(map[string]any)
	}
}

func ensureNestedMap(parent map[string]any, keys ...string) map[string]any {
	cur := parent
	for _, key := range keys {
		existing, ok := cur[key].(map[string]any)
		if !ok {
			existing = make(map[string]any)
			cur[key] = existing
		}
		cur = existing
	}
	return cur
}

// mountVolume converts a docker run --mount value into a compose long-syntax
// volume mapping.
func mountVolume(value string) (map[string]any, []Warning, error) {
	volume := map[string]any{"type": "volume"}
	var warnings []Warning
	enabled := func(key, raw string, hasValue bool) (bool, error) {
		if !hasValue {
			return true, nil
		}
		parsed, err := strconv.ParseBool(raw)
		if err != nil {
			return false, NewConversionError("invalid boolean %q for mount option %s", raw, key)
		}
		return parsed, nil
	}
	fields, err := csv.NewReader(strings.NewReader(value)).Read()
	if err != nil {
		return nil, nil, NewConversionError("invalid mount %q: %v", value, err)
	}
	for _, part := range fields {
		key, val, hasValue := strings.Cut(strings.TrimSpace(part), "=")
		switch key {
		case "":
		case "type":
			volume["type"] = val
		case "source", "src":
			volume["source"] = val
		case "target", "destination", "dst":
			volume["target"] = val
		case "readonly", "ro":
			if volume["read_only"], err = enabled(key, val, hasValue); err != nil {
				return nil, nil, err
			}
		case "consistency":
			volume["consistency"] = val
		case "bind-propagation":
			ensureNestedMap(volume, "bind")["propagation"] = val
		case "volume-nocopy":
			if ensureNestedMap(volume, "volume")["nocopy"], err = enabled(key, val, hasValue); err != nil {
				return nil, nil, err
			}
		case "volume-subpath":
			ensureNestedMap(volume, "volume")["subpath"] = val
		case "tmpfs-size":
			ensureNestedMap(volume, "tmpfs")["size"] = val
		case "tmpfs-mode":
			mode, parseErr := strconv.ParseUint(val, 8, 32)
			if parseErr != nil {
				return nil, nil, NewConversionError("invalid tmpfs-mode %q: %v", val, parseErr)
			}
			ensureNestedMap(volume, "tmpfs")["mode"] = int64(mode)
		default:
			warnings = append(warnings, Warning{Message: "ignored unsupported mount option " + key})
		}
	}
	if target, _ := volume["target"].(string); target == "" {
		return nil, nil, NewConversionError("mount %q has no target", value)
	}
	return volume, warnings, nil
}

// gpuRequest converts a docker run --gpus value, a CSV of count, device,
// driver and capabilities, into a compose device request mapping.
func gpuRequest(value string) (map[string]any, error) {
	fields, err := csv.NewReader(strings.NewReader(value)).Read()
	if err != nil {
		return nil, NewConversionError("invalid gpus %q: %v", value, err)
	}
	request := map[string]any{"capabilities": []string{"gpu"}}
	for _, field := range fields {
		key, val, hasKey := strings.Cut(field, "=")
		switch {
		case !hasKey || key == "count":
			count := kit.Ternary(hasKey, val, field)
			if count == "all" {
				request["count"] = "all"
				continue
			}
			parsed, parseErr := strconv.ParseInt(count, 10, 64)
			if parseErr != nil {
				return nil, NewConversionError("invalid gpu count %q", count)
			}
			request["count"] = parsed
		case key == "device":
			request["device_ids"] = strings.Split(val, ",")
		case key == "driver":
			request["driver"] = val
		case key == "capabilities":
			request["capabilities"] = strings.Split(val, ",")
		default:
			return nil, NewConversionError("unsupported gpus option %q", key)
		}
	}
	if request["count"] != nil && request["device_ids"] != nil {
		return nil, NewConversionError("gpus %q sets both count and device", value)
	}
	return request, nil
}

func registerVolume(volumes map[string]map[string]any, value string) error {
	volume, err := format.ParseVolume(value)
	if err != nil {
		return NewConversionError("invalid volume %q: %v", value, err)
	}
	if volume.Type != composeTypes.VolumeTypeVolume || volume.Source == "" || strings.Contains(volume.Source, "$") {
		return nil
	}
	volumes[volume.Source] = map[string]any{"external": true}
	return nil
}
