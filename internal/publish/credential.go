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

package publish

import "strings"

const (
	// ProviderName is the gateway provider a stage-3 publish sandbox attaches.
	// Its profile is checked in at config/bootstrap/forgejo-push-profile.yaml
	// and must be imported by a workspace admin.
	ProviderName = "joczbox-forgejo-push"
	// PlaceholderPrefix is the prefix the gateway uses for an injected
	// credential placeholder. A value with this prefix is not usable outside
	// the gateway and must never be treated as a real credential.
	PlaceholderPrefix = "openshell:resolve:env:"
)

// IsPlaceholder reports whether a value is a gateway credential placeholder.
func IsPlaceholder(value string) bool {
	return strings.HasPrefix(strings.TrimSpace(value), PlaceholderPrefix)
}
