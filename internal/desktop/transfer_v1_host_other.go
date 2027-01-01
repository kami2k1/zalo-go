//go:build !windows || !amd64

package desktop

func installedV1Reader() (bin, addon string, err error) {
	return "", "", errV1ReaderUnavailable
}
