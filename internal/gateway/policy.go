/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package gateway

import (
	"fmt"
	"sort"

	"sigs.k8s.io/yaml"
)

// Policy is the sandbox policy document the operator passes at create. It is
// deliberately its own type: the controller and the policy profile must not
// depend on the SDK.
type Policy struct {
	Version         uint32
	Filesystem      *FilesystemPolicy
	Landlock        *LandlockPolicy
	Process         *ProcessPolicy
	NetworkPolicies map[string]NetworkPolicyRule
}

// FilesystemPolicy controls which paths the sandbox may touch.
type FilesystemPolicy struct {
	IncludeWorkdir bool
	ReadOnly       []string
	ReadWrite      []string
}

// LandlockPolicy configures the Landlock LSM compatibility mode.
type LandlockPolicy struct {
	Compatibility string
}

// ProcessPolicy controls the identity of sandboxed processes.
type ProcessPolicy struct {
	RunAsUser  string
	RunAsGroup string
}

// NetworkPolicyRule is one named egress rule.
type NetworkPolicyRule struct {
	Name      string
	Endpoints []PolicyEndpoint
	Binaries  []PolicyBinary
}

// PolicyEndpoint is one host and port a rule admits.
type PolicyEndpoint struct {
	Host string
	Port uint32
}

// PolicyBinary is one binary allowed to use a rule.
type PolicyBinary struct {
	Path string
}

// ParsePolicyProfile reads the policy profile YAML (the same document the shell
// workflow passed to `sandbox create --policy`) and validates it.
func ParsePolicyProfile(data []byte) (Policy, error) {
	var raw struct {
		Version    uint32 `json:"version"`
		Filesystem *struct {
			IncludeWorkdir bool     `json:"include_workdir"`
			ReadOnly       []string `json:"read_only"`
			ReadWrite      []string `json:"read_write"`
		} `json:"filesystem_policy"`
		Landlock *struct {
			Compatibility string `json:"compatibility"`
		} `json:"landlock"`
		Process *struct {
			RunAsUser  string `json:"run_as_user"`
			RunAsGroup string `json:"run_as_group"`
		} `json:"process_policy"`
		NetworkPolicies map[string]struct {
			Name      string `json:"name"`
			Endpoints []struct {
				Host string `json:"host"`
				Port uint32 `json:"port"`
			} `json:"endpoints"`
			Binaries []struct {
				Path string `json:"path"`
			} `json:"binaries"`
		} `json:"network_policies"`
	}
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return Policy{}, fmt.Errorf("policy profile: invalid YAML: %w", err)
	}
	if raw.Version == 0 {
		return Policy{}, fmt.Errorf("policy profile: version is required")
	}
	if raw.Filesystem == nil && raw.Landlock == nil && raw.Process == nil && len(raw.NetworkPolicies) == 0 {
		return Policy{}, fmt.Errorf("policy profile: at least one policy section is required")
	}

	policy := Policy{Version: raw.Version}
	if raw.Filesystem != nil {
		policy.Filesystem = &FilesystemPolicy{
			IncludeWorkdir: raw.Filesystem.IncludeWorkdir,
			ReadOnly:       append([]string(nil), raw.Filesystem.ReadOnly...),
			ReadWrite:      append([]string(nil), raw.Filesystem.ReadWrite...),
		}
	}
	if raw.Landlock != nil {
		policy.Landlock = &LandlockPolicy{Compatibility: raw.Landlock.Compatibility}
	}
	if raw.Process != nil {
		policy.Process = &ProcessPolicy{RunAsUser: raw.Process.RunAsUser, RunAsGroup: raw.Process.RunAsGroup}
	}
	if len(raw.NetworkPolicies) > 0 {
		policy.NetworkPolicies = make(map[string]NetworkPolicyRule, len(raw.NetworkPolicies))
		for key, rule := range raw.NetworkPolicies {
			name := rule.Name
			if name == "" {
				name = key
			}
			converted := NetworkPolicyRule{
				Name:      name,
				Endpoints: make([]PolicyEndpoint, 0, len(rule.Endpoints)),
				Binaries:  make([]PolicyBinary, 0, len(rule.Binaries)),
			}
			for _, endpoint := range rule.Endpoints {
				if endpoint.Host == "" || endpoint.Port == 0 {
					return Policy{}, fmt.Errorf("policy profile: rule %q has an endpoint without host or port", key)
				}
				converted.Endpoints = append(converted.Endpoints, PolicyEndpoint{Host: endpoint.Host, Port: endpoint.Port})
			}
			for _, binary := range rule.Binaries {
				if binary.Path == "" {
					return Policy{}, fmt.Errorf("policy profile: rule %q has a binary without a path", key)
				}
				converted.Binaries = append(converted.Binaries, PolicyBinary{Path: binary.Path})
			}
			if len(converted.Endpoints) == 0 || len(converted.Binaries) == 0 {
				// OpenShell enforces binary identity: an empty binaries list does
				// not mean "any". Refuse rather than create a dead rule.
				return Policy{}, fmt.Errorf("policy profile: rule %q needs at least one endpoint and one binary", key)
			}
			policy.NetworkPolicies[key] = converted
		}
	}
	return policy, nil
}

// NetworkPolicyKeys returns the rule keys in a stable order (logging and tests).
func (p Policy) NetworkPolicyKeys() []string {
	keys := make([]string, 0, len(p.NetworkPolicies))
	for key := range p.NetworkPolicies {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
