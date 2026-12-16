/*
The MIT License (MIT)

Copyright (c) 2022-2026 Reliza Incorporated (Reliza (tm), https://reliza.io)

Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the "Software"),
to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense,
and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY,
WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
*/
package cli

import (
	"encoding/json"
)

// testEntry is one deployment of a test export: a Helm component and, unless
// noApp, the application component of the same group with its properties.
type testEntry struct {
	Group       string
	Address     string
	Version     string
	HashAlg     string // empty: no hash
	Hash        string
	Integration string // the integrationType property; empty: none
	Values      string // the CONFIGURATION property; empty: none
	HelmAppVer  string // the HELM_APP_VERSION property; empty: none
	AppVersion  string // the application component's version
	NoApp       bool
	// MoreHashes are further hashes of the chart after the first, each an
	// algorithm in the export's spelling and a value.
	MoreHashes [][2]string
}

// goldenEntry is the golden deployment as an entry of the export.
func goldenEntry() testEntry {
	return testEntry{
		Group:      goldenName,
		Address:    goldenChartUri,
		Version:    goldenVersion,
		HashAlg:    "SHA-256",
		Hash:       goodShopSha256,
		Values:     goldenValues,
		HelmAppVer: goldenAppVer,
		AppVersion: "9.9.9",
	}
}

// exportJSON writes a CycloneDX export as ReARM sends it, for the entries.
func exportJSON(entries ...testEntry) string {
	type prop struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	}
	type hash struct {
		Alg     string `json:"alg"`
		Content string `json:"content"`
	}
	type comp struct {
		Type       string `json:"type"`
		Name       string `json:"name"`
		Group      string `json:"group,omitempty"`
		Version    string `json:"version,omitempty"`
		MimeType   string `json:"mime-type,omitempty"`
		Hashes     []hash `json:"hashes,omitempty"`
		Properties []prop `json:"properties,omitempty"`
	}
	var comps []comp
	for _, e := range entries {
		c := comp{Type: "file", Name: e.Address, Group: e.Group, Version: e.Version, MimeType: HelmMimeType}
		if e.HashAlg != "" || e.Hash != "" {
			c.Hashes = []hash{{Alg: e.HashAlg, Content: e.Hash}}
		}
		for _, h := range e.MoreHashes {
			c.Hashes = append(c.Hashes, hash{Alg: h[0], Content: h[1]})
		}
		comps = append(comps, c)
		if e.NoApp {
			continue
		}
		app := comp{Type: "application", Name: "app", Group: e.Group, Version: e.AppVersion}
		if e.Integration != "" {
			app.Properties = append(app.Properties, prop{"reliza:devops:integrationType", e.Integration})
		}
		if e.Values != "" {
			app.Properties = append(app.Properties, prop{"CONFIGURATION", e.Values})
		}
		if e.HelmAppVer != "" {
			app.Properties = append(app.Properties, prop{"HELM_APP_VERSION", e.HelmAppVer})
		}
		comps = append(comps, app)
	}
	out, _ := json.Marshal(map[string]any{"bomFormat": "CycloneDX", "specVersion": "1.6", "version": 1, "components": comps})
	return string(out)
}
