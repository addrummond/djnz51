package bench

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/addrummond/djnz51/internal/ihex"
	"github.com/addrummond/djnz51/internal/sim"
)

const root = ".bench"
const layout = "EFM8SB1/reset-0000/code-0800"

var modes = []string{"SPEED", "SIZE"}

type manifest struct {
	Schema                                           int
	Target, SourceHash, VectorHash, HexHash, MapHash string
	Tools, Flags                                     []string
	Mailbox                                          sim.Mailbox
	Ranges                                           []ihex.Range
	Bytes                                            int
	Status                                           string
}

func hash(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func flags(mode string) []string {
	return []string{"SMALL", "ROM(COMPACT)", "INTPROMOTE", "INCDIR(.)", "OPTIMIZE(9," + mode + ")", "DEFINE(NDEBUG)", "DEBUG"}
}
func environment(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// Line addresses come from the exact fixture, including its comments.
func mailbox(src, listing []byte) (sim.Mailbox, error) {
	var m sim.Mailbox
	entrySymbols := listing
	if module := regexp.MustCompile(`(?ms)^ +------- +MODULE +TEST[ \r]*$.*?^ +------- +ENDMOD +TEST[ \r]*$`).Find(listing); module != nil {
		entrySymbols = module
	}
	for _, field := range []struct {
		pattern string
		addr    *uint16
	}{
		{"D:([0-9A-F]+)H +PUBLIC +COMMAND", &m.Command},
		{"D:([0-9A-F]+)H +PUBLIC +SAMPLE", &m.Sample},
		{"D:([0-9A-F]+)H +PUBLIC +RESPONSE", &m.Response},
		{"request = command;", &m.Ready}, {"while (1) {}", &m.Done},
	} {
		p := field.pattern
		if !strings.HasPrefix(p, "D:") {
			i := bytes.Index(src, []byte(p))
			if i < 0 {
				return m, fmt.Errorf("missing fixture marker %s", p)
			}
			p = fmt.Sprintf("C:([0-9A-F]+)H +LINE# +%d", 1+bytes.Count(src[:i], []byte{'\n'}))
		}
		match := regexp.MustCompile("(?mi)^ +" + p + "[ \\r]*$").FindSubmatch(entrySymbols)
		if match == nil {
			return m, fmt.Errorf("missing map entry %s", p)
		}
		n, err := strconv.ParseUint(string(match[1]), 16, 16)
		if err != nil {
			return m, err
		}
		*field.addr = uint16(n)
	}
	return m, nil
}

func inspect(dir string, src inputs, tools, options []string) (manifest, error) {
	var m manifest
	hex, err := os.ReadFile(filepath.Join(dir, "test.hex"))
	if err != nil {
		return m, err
	}
	listing, err := os.ReadFile(filepath.Join(dir, "TEST.M51"))
	if err != nil {
		return m, err
	}
	img, err := ihex.Parse(hex)
	if err != nil {
		return m, err
	}
	if err = img.Validate([]ihex.Range{{Start: 0, End: 2}, {Start: 0x800, End: 0x1ffe}}); err != nil {
		return m, err
	}
	box, err := mailbox(src.entry(), listing)
	if err != nil {
		return m, err
	}
	if img[0] != 2 || img[uint32(box.Done)] != 0x80 || img[uint32(box.Done)+1] != 0xfe || box.Ready < 0x800 {
		return m, fmt.Errorf("unexpected reset or loop layout")
	}
	return manifest{1, layout, src.sourceHash(), vectorHash(src.workload), hash(hex), hash(listing), tools, options, box, img.Ranges(), len(img), "passed"}, nil
}

type keilTools struct {
	wine, prefix string
	paths        map[string]string
}

// Resolve the optional toolchain once, before creating any benchmark outputs.
func configureKeil() (*keilTools, error) {
	bin := os.Getenv("DJNZ51_KEIL_BIN")
	if bin == "" {
		return nil, fmt.Errorf("set DJNZ51_KEIL_BIN to the BIN directory of your licensed Keil C51 installation")
	}
	bin, err := filepath.Abs(bin)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(bin)
	if err != nil {
		return nil, fmt.Errorf("DJNZ51_KEIL_BIN: %w", err)
	}
	paths := make(map[string]string)
	for _, name := range []string{"C51.exe", "BL51.EXE", "OH51.EXE"} {
		for _, entry := range entries {
			if !entry.IsDir() && strings.EqualFold(entry.Name(), name) {
				paths[name] = filepath.Join(bin, entry.Name())
				break
			}
		}
		if paths[name] == "" {
			return nil, fmt.Errorf("DJNZ51_KEIL_BIN: missing %s in %s", name, bin)
		}
	}
	wine, err := exec.LookPath(environment("DJNZ51_WINE", "wine"))
	if err != nil {
		return nil, fmt.Errorf("put Wine on PATH or set DJNZ51_WINE: %w", err)
	}
	wine, err = filepath.Abs(wine)
	if err != nil {
		return nil, err
	}
	prefix, err := filepath.Abs(environment("DJNZ51_WINEPREFIX", filepath.Join(root, "wine")))
	if err != nil {
		return nil, err
	}
	return &keilTools{wine: wine, prefix: prefix, paths: paths}, nil
}

func (k *keilTools) build(dir, mode string, src inputs) (manifest, error) {
	var m manifest
	if err := os.MkdirAll(k.prefix, 0700); err != nil {
		return m, err
	}
	for _, file := range src.files {
		if err := os.WriteFile(filepath.Join(dir, file.Name), file.Data, 0600); err != nil {
			return m, err
		}
	}
	var commands [][]string
	var objects []string
	for _, file := range src.files[:len(src.units)] {
		commands = append(commands, append([]string{"C51.exe", file.Name}, flags(mode)...))
		objects = append(objects, strings.TrimSuffix(file.Name, ".c")+".OBJ")
	}
	commands = append(commands, []string{"BL51.EXE", strings.Join(objects, ","), "TO", "test"}, []string{"OH51.EXE", "test"})
	var versions []string
	for i, argv := range commands {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		cmd := exec.CommandContext(ctx, k.wine, append([]string{k.paths[argv[0]]}, argv[1:]...)...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "WINEPREFIX="+k.prefix, "WINEDEBUG=-all")
		// Wine's server can inherit pipes and hold them open after the tool exits.
		logName := argv[0] + ".log"
		if i > 0 && argv[0] == "C51.exe" {
			logName = argv[1] + "." + logName
		}
		logPath := filepath.Join(dir, logName)
		log, e := os.Create(logPath)
		if e != nil {
			cancel()
			return m, e
		}
		cmd.Stdout, cmd.Stderr = log, log
		e = cmd.Run()
		cancel()
		log.Close()
		out, readErr := os.ReadFile(logPath)
		if readErr != nil {
			return m, readErr
		}
		if e != nil {
			return m, fmt.Errorf("%s: %w\n%s", argv[0], e, out)
		}
		v := regexp.MustCompile("(?m)^(C51 COMPILER|BL51 BANKED|OBJECT TO HEX)[^\\r\\n]*").Find(out)
		if len(v) == 0 {
			return m, fmt.Errorf("unexpected %s output: %s", argv[0], out)
		}
		if i > 0 && argv[0] == "C51.exe" {
			if string(v) != versions[0] {
				return m, fmt.Errorf("unexpected compiler version for %s: %s", argv[1], v)
			}
		} else {
			versions = append(versions, string(v))
		}
	}
	m, err := inspect(dir, src, versions, flags(mode))
	if err != nil {
		return m, err
	}
	if err = check(filepath.Join(dir, "test.hex"), m.Mailbox, src.workload); err != nil {
		return m, err
	}
	b, _ := json.MarshalIndent(m, "", "  ")
	return m, os.WriteFile(filepath.Join(dir, "manifest.json"), b, 0600)
}

func Reference(name string) error {
	w, err := findWorkload(name)
	if err != nil {
		return err
	}
	src, err := readInputs(w)
	if err != nil {
		return err
	}
	k, err := configureKeil()
	if err != nil {
		return err
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		return err
	}
	// Invalidate the selected reference before starting a fresh comparison.
	if err = os.WriteFile(w.selected(), nil, 0600); err != nil {
		return err
	}
	best := 0
	var selected string
	for _, mode := range modes {
		dir, e := os.MkdirTemp(root, mode+"-")
		if e != nil {
			return e
		}
		m, e := k.build(dir, mode, src)
		if e != nil {
			fmt.Printf("%s rejected (%s): %v\n", mode, dir, e)
			continue
		}
		fmt.Printf("%s: %d bytes, ranges %v, trace passed (%s)\n", mode, m.Bytes, m.Ranges, dir)
		if best == 0 || m.Bytes < best {
			best = m.Bytes
			selected = dir
		}
	}
	if selected == "" {
		return fmt.Errorf("unscored: no valid C51 reference")
	}
	return os.WriteFile(w.selected(), []byte(selected), 0600)
}

func load(dir string, src inputs) (manifest, error) {
	var saved manifest
	data, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return saved, err
	}
	if err = json.Unmarshal(data, &saved); err != nil {
		return saved, err
	}
	if len(saved.Tools) != 3 || !(reflect.DeepEqual(saved.Flags, flags("SIZE")) || reflect.DeepEqual(saved.Flags, flags("SPEED"))) {
		return saved, fmt.Errorf("unsupported reference configuration")
	}
	actual, err := inspect(dir, src, saved.Tools, saved.Flags)
	if err != nil {
		return saved, err
	}
	if !reflect.DeepEqual(saved, actual) {
		return saved, fmt.Errorf("stale or mismatched reference")
	}
	return saved, check(filepath.Join(dir, "test.hex"), saved.Mailbox, src.workload)
}
