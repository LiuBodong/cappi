package session

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"

	"github.com/LiuBodong/cappi/internal/ai"
)

const (
	Version = 1
	fileExt = ".jsonl"
)

type Header struct {
	Type      string `json:"type"`
	Version   int    `json:"version"`
	ID        string `json:"id"`
	Timestamp string `json:"timestamp"`
	Cwd       string `json:"cwd"`
}

type EntryType string

const (
	EntryMessage       EntryType = "message"
	EntryCompaction    EntryType = "compaction"
	EntryBranchSummary EntryType = "branch_summary"
	EntryModelChange   EntryType = "model_change"
	EntrySessionInfo   EntryType = "session_info"
	EntryLabel         EntryType = "label"
	// EntryFileCheckpoint 记录某个消息条目对应的工作区文件快照（Details["commit"]）。
	// 它是旁路记录：不挂在 ParentID 消息链上，不移动 leaf，也不进入模型上下文。
	EntryFileCheckpoint EntryType = "file_checkpoint"
	// EntryLeaf 是只用于持久化当前 leaf 选择的元数据条目，不进入树和模型上下文。
	EntryLeaf EntryType = "leaf"
)

type Entry struct {
	Type             EntryType      `json:"type"`
	ID               string         `json:"id"`
	ParentID         *string        `json:"parentId"`
	Timestamp        string         `json:"timestamp"`
	Message          *ai.Message    `json:"message,omitempty"`
	Summary          string         `json:"summary,omitempty"`
	FirstKeptEntryID string         `json:"firstKeptEntryId,omitempty"`
	TokensBefore     int            `json:"tokensBefore,omitempty"`
	Details          map[string]any `json:"details,omitempty"`
	Provider         string         `json:"provider,omitempty"`
	Model            string         `json:"model,omitempty"`
	Name             string         `json:"name,omitempty"`
	TargetID         string         `json:"targetId,omitempty"`
	Label            string         `json:"label,omitempty"`
}

// LabelInfo 是条目上当前生效的标签。
type LabelInfo struct {
	Text      string
	Timestamp string
}

type Manager struct {
	cwd      string
	dir      string
	path     string
	file     *os.File
	header   Header
	entries  []Entry
	context  []ai.Message
	leafID   string
	name     string
	warnings []string
}

// NewManager 生成一个新的会话，但文件延迟到第一条消息才创建。
func NewManager(home, cwd string) (*Manager, error) {
	if home == "" || cwd == "" {
		return nil, errors.New("session: home and cwd are required")
	}
	m := &Manager{cwd: cwd, dir: dirFor(home, cwd)}
	if err := m.resetHeader(); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *Manager) resetHeader() error {
	id, err := newSessionID()
	if err != nil {
		return err
	}
	label := time.Now().UTC().Format("20060102T150405") + "_" + id
	m.path = filepath.Join(m.dir, label+fileExt)
	m.header = Header{
		Type:      "session",
		Version:   Version,
		ID:        id,
		Timestamp: now(),
		Cwd:       m.cwd,
	}
	return nil
}

func (m *Manager) AppendMessage(msg ai.Message) error {
	if err := m.ensureFile(); err != nil {
		return err
	}
	entry := Entry{
		Type:      EntryMessage,
		ID:        newEntryID(),
		ParentID:  m.parentID(),
		Timestamp: now(),
		Message:   &msg,
	}
	if err := m.writeEntry(entry); err != nil {
		return err
	}
	m.entries = append(m.entries, entry)
	m.leafID = entry.ID
	m.context = append(m.context, msg)
	return nil
}

func (m *Manager) AppendCompaction(summary, firstKeptEntryID string, tokensBefore int, details map[string]any) error {
	if err := m.ensureFile(); err != nil {
		return err
	}
	entry := Entry{
		Type:             EntryCompaction,
		ID:               newEntryID(),
		ParentID:         m.parentID(),
		Timestamp:        now(),
		Summary:          summary,
		FirstKeptEntryID: firstKeptEntryID,
		TokensBefore:     tokensBefore,
		Details:          details,
	}
	if err := m.writeEntry(entry); err != nil {
		return err
	}
	m.entries = append(m.entries, entry)
	m.leafID = entry.ID
	m.rebuild()
	return nil
}

func (m *Manager) AppendBranchSummary(summary string, details map[string]any) error {
	if err := m.ensureFile(); err != nil {
		return err
	}
	entry := Entry{
		Type:      EntryBranchSummary,
		ID:        newEntryID(),
		ParentID:  m.parentID(),
		Timestamp: now(),
		Summary:   summary,
		Details:   details,
	}
	if err := m.writeEntry(entry); err != nil {
		return err
	}
	m.entries = append(m.entries, entry)
	m.leafID = entry.ID
	m.rebuild()
	return nil
}

func (m *Manager) AppendModelChange(provider, model string) error {
	if err := m.ensureFile(); err != nil {
		return err
	}
	entry := Entry{
		Type:      EntryModelChange,
		ID:        newEntryID(),
		ParentID:  m.parentID(),
		Timestamp: now(),
		Provider:  provider,
		Model:     model,
	}
	if err := m.writeEntry(entry); err != nil {
		return err
	}
	m.entries = append(m.entries, entry)
	m.leafID = entry.ID
	m.rebuild()
	return nil
}

func (m *Manager) AppendSessionInfo(name string) error {
	if err := m.ensureFile(); err != nil {
		return err
	}
	entry := Entry{
		Type:      EntrySessionInfo,
		ID:        newEntryID(),
		ParentID:  m.parentID(),
		Timestamp: now(),
		Name:      name,
	}
	if err := m.writeEntry(entry); err != nil {
		return err
	}
	m.entries = append(m.entries, entry)
	m.leafID = entry.ID
	m.name = name
	return nil
}

// AppendLabel 给已有条目打标签，空标签表示清除。标签作为普通树节点追加，
// 不改写历史；旧版本读到未知类型时会忽略，不影响上下文。
// AppendFileCheckpoint 为指定消息条目记录一份工作区快照；不改变当前 leaf 和上下文。
func (m *Manager) AppendFileCheckpoint(targetID string, details map[string]any) error {
	if err := m.ensureFile(); err != nil {
		return err
	}
	entry := Entry{
		Type:      EntryFileCheckpoint,
		ID:        newEntryID(),
		ParentID:  nil,
		Timestamp: now(),
		TargetID:  targetID,
		Details:   details,
	}
	if err := m.writeEntry(entry); err != nil {
		return err
	}
	m.entries = append(m.entries, entry)
	return nil
}

func (m *Manager) AppendLabel(targetID, label string) error {
	if err := m.ensureFile(); err != nil {
		return err
	}
	entry := Entry{
		Type:      EntryLabel,
		ID:        newEntryID(),
		ParentID:  m.parentID(),
		Timestamp: now(),
		TargetID:  targetID,
		Label:     label,
	}
	if err := m.writeEntry(entry); err != nil {
		return err
	}
	m.entries = append(m.entries, entry)
	m.leafID = entry.ID
	return nil
}

// CollectLabels 按顺序折叠标签条目：后写的覆盖先写的，空标签删除之前的标记。
func CollectLabels(entries []Entry) map[string]LabelInfo {
	labels := map[string]LabelInfo{}
	for _, entry := range entries {
		if entry.Type != EntryLabel || entry.TargetID == "" {
			continue
		}
		if entry.Label == "" {
			delete(labels, entry.TargetID)
			continue
		}
		labels[entry.TargetID] = LabelInfo{Text: entry.Label, Timestamp: entry.Timestamp}
	}
	return labels
}

func (m *Manager) Context() []ai.Message {
	return append([]ai.Message(nil), m.context...)
}

func (m *Manager) PathEntries() []Entry {
	return pathEntries(m.entries, m.leafID)
}

func (m *Manager) LeafID() string {
	return m.leafID
}

func (m *Manager) Fork(entryID string) error {
	found := false
	for _, entry := range m.entries {
		if entry.ID == entryID {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("entry %q not found", entryID)
	}
	if err := m.writeLeafMarker(entryID); err != nil {
		return err
	}
	m.leafID = entryID
	m.rebuild()
	return nil
}

func (m *Manager) writeLeafMarker(targetID string) error {
	if err := m.ensureFile(); err != nil {
		return err
	}
	entry := Entry{
		Type:      EntryLeaf,
		ID:        newEntryID(),
		ParentID:  m.parentID(),
		Timestamp: now(),
		TargetID:  targetID,
	}
	return m.writeEntry(entry)
}

// ResetLeaf 把 leaf 移到所有条目之前，下一条消息将成为新的根。
func (m *Manager) ResetLeaf() {
	if m.file != nil && len(m.entries) > 0 {
		if err := m.writeLeafMarker(""); err != nil {
			m.warnings = append(m.warnings, fmt.Sprintf("write leaf marker: %v", err))
		}
	}
	m.leafID = ""
	m.rebuild()
}

func (m *Manager) Entries() []Entry {
	return append([]Entry(nil), m.entries...)
}

func (m *Manager) Warnings() []string {
	return append([]string(nil), m.warnings...)
}

func (m *Manager) ID() string { return m.header.ID }

func (m *Manager) Label() string {
	return strings.TrimSuffix(filepath.Base(m.path), fileExt)
}

func (m *Manager) Name() string { return m.name }

func (m *Manager) Path() string { return m.path }

func (m *Manager) MessageCount() int {
	count := 0
	for _, entry := range m.PathEntries() {
		if entry.Type == EntryMessage {
			count++
		}
	}
	return count
}

func (m *Manager) New() error {
	if err := m.Close(); err != nil {
		return err
	}
	m.entries = nil
	m.context = nil
	m.leafID = ""
	m.name = ""
	m.warnings = nil
	return m.resetHeader()
}

func (m *Manager) Close() error {
	if m.file == nil {
		return nil
	}
	_ = syscall.Flock(int(m.file.Fd()), syscall.LOCK_UN)
	err := m.file.Close()
	m.file = nil
	return err
}

func (m *Manager) ensureFile() error {
	if m.file != nil {
		return nil
	}
	if err := os.MkdirAll(m.dir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(m.path, os.O_CREATE|os.O_EXCL|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("create session %s: %w", m.path, err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return fmt.Errorf("session is already open: %s", m.path)
	}
	m.file = f
	if err := m.writeHeader(); err != nil {
		_ = m.Close()
		return err
	}
	return nil
}

func (m *Manager) writeHeader() error {
	data, err := json.Marshal(m.header)
	if err != nil {
		return err
	}
	return m.writeLine(data)
}

func (m *Manager) writeEntry(entry Entry) error {
	data, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	return m.writeLine(data)
}

func (m *Manager) writeLine(data []byte) error {
	data = append(data, '\n')
	if _, err := m.file.Write(data); err != nil {
		return err
	}
	return m.file.Sync()
}

func (m *Manager) parentID() *string {
	if m.leafID == "" {
		return nil
	}
	id := m.leafID
	return &id
}

func (m *Manager) rebuild() {
	m.context = buildContextPath(m.entries, m.leafID)
}

func pathEntries(entries []Entry, leafID string) []Entry {
	byID := make(map[string]Entry, len(entries))
	for _, entry := range entries {
		byID[entry.ID] = entry
	}

	var path []Entry
	id := leafID
	for id != "" {
		entry, ok := byID[id]
		if !ok {
			break
		}
		path = append(path, entry)
		if entry.ParentID == nil {
			break
		}
		id = *entry.ParentID
	}
	for i, j := 0, len(path)-1; i < j; i, j = i+1, j-1 {
		path[i], path[j] = path[j], path[i]
	}
	return path
}

// BranchEntriesAfter 返回 leaf 到 forkPointID 之间（不含 forkPointID）的条目，
// 按时间顺序排列。forkPointID 不在 leaf 的路径上时返回整条活跃分支，
// 保证调用方总能拿到被放弃的内容。
func BranchEntriesAfter(entries []Entry, leafID, forkPointID string) []Entry {
	byID := make(map[string]Entry, len(entries))
	for _, entry := range entries {
		byID[entry.ID] = entry
	}
	var tail []Entry
	id := leafID
	for id != "" && id != forkPointID {
		entry, ok := byID[id]
		if !ok {
			break
		}
		tail = append(tail, entry)
		if entry.ParentID == nil {
			id = ""
			break
		}
		id = *entry.ParentID
	}
	if id != forkPointID {
		return pathEntries(entries, leafID)
	}
	for i, j := 0, len(tail)-1; i < j; i, j = i+1, j-1 {
		tail[i], tail[j] = tail[j], tail[i]
	}
	return tail
}

func buildContextPath(entries []Entry, leafID string) []ai.Message {
	path := pathEntries(entries, leafID)
	last := -1
	for i := len(path) - 1; i >= 0; i-- {
		if path[i].Type == EntryCompaction {
			last = i
			break
		}
	}
	start := 0
	var context []ai.Message
	if last >= 0 {
		context = append(context, summaryMessage(path[last].Summary))
		start = last + 1
		for i := 0; i < last; i++ {
			if path[i].ID == path[last].FirstKeptEntryID {
				start = i
				break
			}
		}
	}
	for _, entry := range path[start:] {
		switch entry.Type {
		case EntryMessage:
			if entry.Message != nil {
				context = append(context, *entry.Message)
			}
		case EntryBranchSummary:
			if entry.Summary != "" {
				context = append(context, summaryMessage(entry.Summary))
			}
		}
	}
	return context
}

func summaryMessage(summary string) ai.Message {
	return ai.Message{
		Role: ai.RoleUser,
		Content: []ai.Block{{
			Type: ai.BlockText,
			Text: "<conversation_summary>\n" + summary + "\n</conversation_summary>",
		}},
		Timestamp: time.Now().UnixMilli(),
	}
}

func Open(path, cwd string) (*Manager, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND, 0)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("session is already open: %s", path)
	}

	m := &Manager{
		cwd:  cwd,
		dir:  filepath.Dir(path),
		path: path,
		file: f,
	}
	if err := m.load(); err != nil {
		_ = m.Close()
		return nil, err
	}
	if m.header.Cwd != cwd {
		_ = m.Close()
		return nil, fmt.Errorf("session cwd is %q, current cwd is %q", m.header.Cwd, cwd)
	}
	if _, err := os.Stat(m.header.Cwd); err != nil {
		_ = m.Close()
		return nil, fmt.Errorf("session cwd %s: %w", m.header.Cwd, err)
	}
	return m, nil
}

func (m *Manager) load() error {
	if _, err := m.file.Seek(0, 0); err != nil {
		return err
	}
	reader := bufio.NewReader(m.file)
	lineNo := 0
	headerRead := false
	for {
		line, err := reader.ReadBytes('\n')
		if len(strings.TrimSpace(string(line))) > 0 {
			lineNo++
			if !headerRead {
				if err := json.Unmarshal(line, &m.header); err != nil {
					return fmt.Errorf("parse session header: %w", err)
				}
				if m.header.Type != "session" || m.header.Version != Version {
					return fmt.Errorf("unsupported session header: type=%q version=%d", m.header.Type, m.header.Version)
				}
				headerRead = true
			} else {
				var entry Entry
				if err := json.Unmarshal(line, &entry); err != nil {
					m.warnings = append(m.warnings, fmt.Sprintf("line %d: %v", lineNo, err))
				} else if entry.Type == EntryLeaf {
					if entry.TargetID == "" {
						m.leafID = ""
					} else if hasEntry(m.entries, entry.TargetID) {
						m.leafID = entry.TargetID
					} else {
						m.warnings = append(m.warnings, fmt.Sprintf("line %d: leaf target %q not found", lineNo, entry.TargetID))
					}
				} else {
					m.entries = append(m.entries, entry)
					if entry.Type != EntryFileCheckpoint {
						m.leafID = entry.ID
					}
					if entry.Type == EntrySessionInfo {
						m.name = entry.Name
					}
				}
			}
		}
		if err != nil {
			if errors.Is(err, os.ErrClosed) {
				return err
			}
			break
		}
	}
	if !headerRead {
		return errors.New("empty session file")
	}
	// 上次崩溃可能留下没有换行的半截行；先补一个换行，避免之后追加的记录
	// 和残行粘在一起。
	if err := ensureTrailingNewline(m.file); err != nil {
		return fmt.Errorf("repair session trailing newline: %w", err)
	}
	m.rebuild()
	return nil
}

func hasEntry(entries []Entry, id string) bool {
	for _, entry := range entries {
		if entry.ID == id {
			return true
		}
	}
	return false
}

func ensureTrailingNewline(f *os.File) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Size() == 0 {
		return nil
	}
	var last [1]byte
	if _, err := f.ReadAt(last[:], info.Size()-1); err != nil {
		return err
	}
	if last[0] == '\n' {
		return nil
	}
	if _, err := f.Write([]byte("\n")); err != nil {
		return err
	}
	return f.Sync()
}

// effectiveLeaf 根据按写入顺序排列的条目计算当前 leaf；叶子标记优先覆盖前面的条目。
func effectiveLeaf(entries []Entry) string {
	leaf := ""
	for _, entry := range entries {
		if entry.Type == EntryLeaf {
			leaf = entry.TargetID
			continue
		}
		if entry.Type == EntryFileCheckpoint {
			continue
		}
		if entry.ID != "" {
			leaf = entry.ID
		}
	}
	return leaf
}

// OpenLatest 打开当前目录最近一个有消息的会话；没有时返回 nil, nil。
func OpenLatest(home, cwd string) (*Manager, error) {
	dir := dirFor(home, cwd)
	names, err := sessionFiles(dir)
	if err != nil {
		return nil, err
	}
	for i := len(names) - 1; i >= 0; i-- {
		path := filepath.Join(dir, names[i])
		ok, err := hasEntries(path)
		if err != nil {
			return nil, err
		}
		if ok {
			return Open(path, cwd)
		}
	}
	return nil, nil
}

func OpenByID(home, cwd, id string) (*Manager, error) {
	dir := dirFor(home, cwd)
	names, err := sessionFiles(dir)
	if err != nil {
		return nil, err
	}
	suffix := "_" + strings.TrimSuffix(id, fileExt) + fileExt
	for _, name := range names {
		if strings.HasSuffix(name, suffix) {
			return Open(filepath.Join(dir, name), cwd)
		}
	}
	return nil, fmt.Errorf("session %q not found", id)
}

func sessionFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	type fileInfo struct {
		name string
		mod  time.Time
	}
	var infos []fileInfo
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), fileExt) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		infos = append(infos, fileInfo{name: entry.Name(), mod: info.ModTime()})
	}
	sort.Slice(infos, func(i, j int) bool {
		if infos[i].mod.Equal(infos[j].mod) {
			return infos[i].name < infos[j].name
		}
		return infos[i].mod.Before(infos[j].mod)
	})
	names := make([]string, 0, len(infos))
	for _, info := range infos {
		names = append(names, info.name)
	}
	return names, nil
}

func hasEntries(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	reader := bufio.NewReader(f)
	headerRead := false
	for {
		line, err := reader.ReadBytes('\n')
		if len(strings.TrimSpace(string(line))) > 0 {
			if headerRead {
				return true, nil
			}
			headerRead = true
		}
		if err != nil {
			return false, nil
		}
	}
}

func dirFor(home, cwd string) string {
	return filepath.Join(home, "sessions", EscapeCwd(cwd))
}

func EscapeCwd(cwd string) string {
	cwd = strings.TrimPrefix(cwd, "/")
	replacer := strings.NewReplacer("/", "-", "\\", "-", ":", "-")
	return "--" + replacer.Replace(cwd) + "--"
}

func newSessionID() (string, error) {
	id, err := uuid.NewV7()
	if err != nil {
		id = uuid.New()
	}
	return id.String(), nil
}

func newEntryID() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%08x", time.Now().UnixNano()&0xffffffff)
	}
	return hex.EncodeToString(b[:])
}

func now() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}
