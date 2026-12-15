package main

const appTestMarker = "autohub-app-tests-v1.json"
const appTestHeader = "X-AutoHub-App-Tests"
const appTestAction = "AutoHubAppTestV1"

type appTestParams struct {
	Operation string         `json:"operation"`
	Install   *InstallSource `json:"install,omitempty"`
	Package   string         `json:"package"`
}

func isAppTest(operation string) bool {
	switch operation {
	case "InstallApp", "UninstallApp", "ClearAppData", "CheckAppInstalled":
		return true
	}
	return false
}

func (p appTestParams) valid(incomplete bool) bool {
	return isAppTest(p.Operation) && p.Package != "dev.autohub.app" &&
		(incomplete && p.Package == "" || validAndroidPackage(p.Package))
}
