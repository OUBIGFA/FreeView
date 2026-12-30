package designpreview

import "errors"

const shellDLLName = "FreeViewDesign.dll"

// ShellState is a live snapshot, not the format selection recorded by MSI.
type ShellState struct {
	Formats   []ShellFormat
	ShowIcons bool
}

type ShellFormat struct {
	Extension                      string
	Thumbnail, Preview             ShellProvider
	OverlayVisible, OverlayManaged bool
	Error                          string
}

type ShellProvider struct {
	Name, CLSID, Server string
	Missing, Blocked    bool
}

var ErrOverlayChanged = errors.New("another program changed this file type's overlay; its setting was preserved")

func overlayFormat(ext string) bool { return ext == ".psd" || ext == ".psb" || ext == ".svg" }
