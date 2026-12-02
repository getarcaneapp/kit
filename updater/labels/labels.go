// Package labels reads the container labels that tell the updater whether a container opts out, is an
// Arcane server or agent that updates itself, belongs to Swarm, and how it wants to be stopped.
package labels

import (
	"strings"

	"kit.getarcane.app"
)

type (
	// RedeployCheck describes the container ShouldDisableArcaneServerRedeploy checks and the
	// lookup of the container the caller itself runs in.
	RedeployCheck struct {
		// CurrentErr is the error from looking up CurrentContainerID, if any.
		CurrentErr error
		// Labels are the checked container's labels.
		Labels map[string]string
		// ContainerID is the checked container's ID or ID prefix.
		ContainerID string
		// CurrentContainerID is the ID or ID prefix of the container the caller runs in.
		CurrentContainerID string
	}
)

const (
	// LabelArcane identifies an Arcane server container.
	LabelArcane = "com.getarcaneapp.arcane"
	// LabelArcaneLegacyServer identifies pre-migration Arcane server containers.
	LabelArcaneLegacyServer = "com.getarcaneapp.arcane.server"
	// LabelArcaneAgent identifies an Arcane agent container.
	LabelArcaneAgent = "com.getarcaneapp.arcane.agent"
	// LabelUpdater controls updater participation.
	LabelUpdater = "com.getarcaneapp.arcane.updater"
	// LabelUpdateStrategy selects digest or tag updates.
	LabelUpdateStrategy = LabelUpdater + ".strategy"
	// LabelUpdateConstraint limits eligible semantic versions.
	LabelUpdateConstraint = LabelUpdater + ".constraint"
	// LabelUpdateTagPattern selects tags and optionally captures their version.
	LabelUpdateTagPattern = LabelUpdater + ".tag-pattern"
	// LabelConfiguredImage holds the image reference a container was configured with when the updater had to run it from an image ID.
	LabelConfiguredImage = LabelUpdater + ".configured-image"
	// LabelSwarmServiceID identifies a Docker Swarm task.
	LabelSwarmServiceID = "com.docker.swarm.service.id"
	// LabelSwarmServiceName identifies a Docker Swarm task.
	LabelSwarmServiceName = "com.docker.swarm.service.name"
	// LabelDependsOn declares updater restart dependencies.
	LabelDependsOn = "com.getarcaneapp.arcane.depends-on"
	// LabelStopSignal declares a custom stop signal.
	LabelStopSignal = "com.getarcaneapp.arcane.stop-signal"
)

// IsArcaneContainer reports whether labels identify an Arcane self-update target.
func IsArcaneContainer(labels map[string]string) bool {
	return hasTruthyLabel(labels, LabelArcane) || hasTruthyLabel(labels, LabelArcaneLegacyServer) || IsArcaneAgentContainer(labels)
}

// IsArcaneServerContainer reports whether labels identify an Arcane server.
func IsArcaneServerContainer(labels map[string]string) bool {
	return (hasTruthyLabel(labels, LabelArcane) || hasTruthyLabel(labels, LabelArcaneLegacyServer)) && !IsArcaneAgentContainer(labels)
}

// ShouldDisableArcaneServerRedeploy reports whether redeploy or edit should be
// blocked because the container is the running Arcane server or agent. An Arcane
// container is blocked whenever the current container cannot be identified.
func ShouldDisableArcaneServerRedeploy(check RedeployCheck) bool {
	if !IsArcaneContainer(check.Labels) {
		return false
	}

	current := strings.TrimSpace(check.CurrentContainerID)
	if check.CurrentErr != nil || current == "" {
		return true
	}
	containerID := strings.TrimSpace(check.ContainerID)
	return containerID != "" && (strings.HasPrefix(containerID, current) || strings.HasPrefix(current, containerID))
}

// IsArcaneAgentContainer reports whether labels identify an Arcane agent.
//
//nolint:shimbad // exported predicate binding the agent label constant; part of the public API.
func IsArcaneAgentContainer(labels map[string]string) bool {
	return hasTruthyLabel(labels, LabelArcaneAgent)
}

// IsUpdateDisabled reports whether labels opt out of updates.
func IsUpdateDisabled(labels map[string]string) bool {
	value, ok := Lookup(labels, LabelUpdater)
	enabled, recognized := kit.ParseBool(value)
	return ok && recognized && !enabled
}

// IsSwarmTask reports whether labels identify a Docker Swarm task.
func IsSwarmTask(labels map[string]string) bool {
	serviceID, _ := Lookup(labels, LabelSwarmServiceID)
	serviceName, _ := Lookup(labels, LabelSwarmServiceName)
	return strings.TrimSpace(serviceID) != "" || strings.TrimSpace(serviceName) != ""
}

// StopSignal returns a custom stop signal from labels.
func StopSignal(labels map[string]string) string {
	value, ok := Lookup(labels, LabelStopSignal)
	if !ok {
		return ""
	}
	return strings.TrimSpace(strings.ToUpper(value))
}

// Lookup returns the value for target, checking an exact key match before falling back to a case-insensitive scan.
func Lookup(labels map[string]string, target string) (string, bool) {
	if value, ok := labels[target]; ok {
		return value, true
	}
	for key, value := range labels {
		if strings.EqualFold(key, target) {
			return value, true
		}
	}
	return "", false
}

func hasTruthyLabel(labels map[string]string, target string) bool {
	value, ok := Lookup(labels, target)
	truthy, _ := kit.ParseBool(value)
	return ok && truthy
}
