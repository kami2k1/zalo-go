package main

import (
	"github.com/tc-hib/winres"
	"github.com/tc-hib/winres/version"
	"os"
)

func must(err error) {
	if err != nil {
		panic(err)
	}
}
func main() {
	file, e := os.Open("tools/app.ico")
	must(e)
	defer file.Close()
	icon, e := winres.LoadICO(file)
	must(e)
	var resources winres.ResourceSet
	must(resources.SetIcon(winres.ID(1), icon))
	vi := version.Info{FileVersion: [4]uint16{0, 1, 0, 0}, ProductVersion: [4]uint16{0, 1, 0, 0}}
	must(vi.Set(version.LangDefault, version.ProductName, "Zalo Go"))
	must(vi.Set(version.LangDefault, version.FileDescription, "Zalo Go"))
	must(vi.Set(version.LangDefault, version.FileVersion, "0.1.0.0"))
	must(vi.Set(version.LangDefault, version.ProductVersion, "0.1.0"))
	must(vi.Set(version.LangDefault, version.OriginalFilename, "ZaloGo.exe"))
	vi.Flags.Prerelease = true
	resources.SetVersionInfo(vi)
	fileOut, e := os.Create("rsrc_windows_amd64.syso")
	must(e)
	defer fileOut.Close()
	must(resources.WriteObject(fileOut, winres.ArchAMD64))
}
