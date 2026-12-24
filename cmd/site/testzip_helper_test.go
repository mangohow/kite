package main

import (
	"archive/zip"
	"io"
)

func newTestZip(w io.Writer) *zip.Writer { return zip.NewWriter(w) }
