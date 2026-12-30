package mcs51

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// Write publishes HEX last so a partial build cannot be used by the runner.
// Callers use a fresh directory or explicitly invalidate prior outputs.
func (out Output) Write(path string) error {
	if err := out.CheckFlash(); err != nil {
		return err
	}
	hex, err := out.Image.Encode()
	if err != nil {
		return err
	}
	if len(out.Map.Interrupts) > 0 || len(HaltPCs(out.Map.Code)) > 0 {
		out.Map.ImageSHA256 = fmt.Sprintf("%x", sha256.Sum256(hex))
	}
	if info := out.Map.Semihosting; info != nil {
		copy := *info
		copy.SHA256 = fmt.Sprintf("%x", sha256.Sum256(hex))
		out.Map.Semihosting = &copy
	}
	if err = out.WriteReport(path); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".hex-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	_, err = temp.Write(hex)
	if closeErr := temp.Close(); err != nil {
		return err
	} else if closeErr != nil {
		return closeErr
	}
	return os.Rename(temp.Name(), path)
}

// WriteReport saves layout and instruction diagnostics even for oversized images.
func (out Output) WriteReport(path string) error {
	mapping, err := json.MarshalIndent(out.Map, "", "  ")
	if err != nil {
		return err
	}
	if err = os.WriteFile(path+".map", mapping, 0644); err != nil {
		return err
	}
	if err = os.WriteFile(path+".lst", []byte(out.Listing), 0644); err != nil {
		return err
	}
	return nil
}
