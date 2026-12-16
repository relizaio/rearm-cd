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

// Test-only constructors of the checked types. They skip the rules on
// purpose: the call-site tests hand values of shapes the rules refuse (a
// blank, a quote, a leading dash) to the program builder through a
// deployment, to show that a value stays one argument whatever it holds.
// Production code makes these types in cli/names.go only.

import "strings"

func uncheckedName(s string) DeploymentName {
	ns, _, _ := strings.Cut(s, groupSeparator)
	return DeploymentName{text: s, ns: ns}
}

func uncheckedNamespace(s string) Namespace { return Namespace{text: s} }

func uncheckedProduct(s string) ProductName { return ProductName{text: s} }

func uncheckedAddress(s string) ChartAddress { return ChartAddress{text: s} }

func uncheckedVersion(s string) Version { return Version{text: s} }

func uncheckedValues(s string) ValuesFiles { return ValuesFiles{text: s} }

func uncheckedAppVersion(s string) AppVersion { return AppVersion{text: s} }

func uncheckedDigest(algorithm string, value string) Digest {
	return Digest{algorithm: algorithm, hex: value, exportAlgorithm: algorithm}
}

// uncheckedDeployment builds a deployment from texts without the rules.
func uncheckedDeployment(name, ns, product, address, version, values, appVersion string) *RearmDeployment {
	return &RearmDeployment{
		Name:       uncheckedName(name),
		Namespace:  uncheckedNamespace(ns),
		Product:    uncheckedProduct(product),
		ArtUri:     uncheckedAddress(address),
		ArtVersion: uncheckedVersion(version),
		ConfigFile: uncheckedValues(values),
		AppVersion: uncheckedAppVersion(appVersion),
	}
}
