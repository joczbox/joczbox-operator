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

package hypershell

import "context"

// FakeDiscovery is an in-memory Discovery for tests.
type FakeDiscovery struct {
	Gateway     Gateway
	Err         error
	Calls       int
	Invalidated bool
}

func (f *FakeDiscovery) FindGateway(_ context.Context, _ string) (Gateway, error) {
	f.Calls++
	if f.Err != nil {
		return Gateway{}, f.Err
	}
	return f.Gateway, nil
}

// Invalidate records that the cached platform token was dropped.
func (f *FakeDiscovery) Invalidate() { f.Invalidated = true }
