package session

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

type Info struct {
	ID       string
	Label    string
	Name     string
	Path     string
	Messages int
	Modified time.Time
}

// List 只读扫描当前目录的会话，不打开、不加锁。
func List(home, cwd string) ([]Info, error) {
	dir := dirFor(home, cwd)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	var infos []Info
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), fileExt) {
			continue
		}
		info, err := scanSession(filepath.Join(dir, entry.Name()))
		if err != nil {
			continue
		}
		infos = append(infos, info)
	}
	sort.Slice(infos, func(i, j int) bool {
		if infos[i].Modified.Equal(infos[j].Modified) {
			return infos[i].Label > infos[j].Label
		}
		return infos[i].Modified.After(infos[j].Modified)
	})
	return infos, nil
}

// SetName 给会话追加一条 session_info，用于在列表里重命名。
func SetName(path, name string) error {
	header, entries, err := ReadEntries(path)
	if err != nil {
		return err
	}
	_ = header
	file, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("session is already open: %s", path)
	}
	defer syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
	if err := ensureTrailingNewline(file); err != nil {
		return err
	}
	var parent *string
	if id := effectiveLeaf(entries); id != "" {
		parent = &id
	}
	entry := Entry{
		Type:      EntrySessionInfo,
		ID:        newEntryID(),
		ParentID:  parent,
		Timestamp: now(),
		Name:      name,
	}
	data, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	if _, err := file.Write(append(data, '\n')); err != nil {
		return err
	}
	return nil
}

func scanSession(path string) (Info, error) {
	f, err := os.Open(path)
	if err != nil {
		return Info{}, err
	}
	defer f.Close()

	info := Info{
		Label: strings.TrimSuffix(filepath.Base(path), fileExt),
		Path:  path,
	}
	reader := bufio.NewReader(f)
	headerRead := false
	for {
		line, err := reader.ReadBytes('\n')
		if len(strings.TrimSpace(string(line))) > 0 {
			if !headerRead {
				var header Header
				if json.Unmarshal(line, &header) != nil || header.Type != "session" {
					return Info{}, os.ErrInvalid
				}
				info.ID = header.ID
				headerRead = true
			} else {
				var entry Entry
				if json.Unmarshal(line, &entry) == nil {
					if entry.Type == EntryMessage {
						info.Messages++
					}
					if entry.Type == EntrySessionInfo {
						info.Name = entry.Name
					}
				}
			}
		}
		if err != nil {
			break
		}
	}
	if !headerRead {
		return Info{}, os.ErrInvalid
	}
	if stat, err := os.Stat(path); err == nil {
		info.Modified = stat.ModTime()
	}
	return info, nil
}
