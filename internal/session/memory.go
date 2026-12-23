package session

import (
	"os"

	"github.com/LiuBodong/cappi/internal/ai"
)

// Memory 是不落盘的会话，用于 --no-session 和测试。
type Memory struct {
	id      string
	entries []Entry
	context []ai.Message
	leafID  string
	name    string
}

func NewMemory() *Memory {
	id, _ := newSessionID()
	return &Memory{id: id}
}

func (m *Memory) AppendMessage(msg ai.Message) error {
	entry := Entry{
		Type:      EntryMessage,
		ID:        newEntryID(),
		ParentID:  m.parentID(),
		Timestamp: now(),
		Message:   &msg,
	}
	m.entries = append(m.entries, entry)
	m.leafID = entry.ID
	m.context = append(m.context, msg)
	return nil
}

func (m *Memory) AppendCompaction(summary, firstKeptEntryID string, tokensBefore int, details map[string]any) error {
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
	m.entries = append(m.entries, entry)
	m.leafID = entry.ID
	m.context = buildContextPath(m.entries, m.leafID)
	return nil
}

func (m *Memory) AppendBranchSummary(summary string, details map[string]any) error {
	entry := Entry{
		Type:      EntryBranchSummary,
		ID:        newEntryID(),
		ParentID:  m.parentID(),
		Timestamp: now(),
		Summary:   summary,
		Details:   details,
	}
	m.entries = append(m.entries, entry)
	m.leafID = entry.ID
	m.context = buildContextPath(m.entries, m.leafID)
	return nil
}

func (m *Memory) AppendModelChange(provider, model string) error {
	entry := Entry{
		Type:      EntryModelChange,
		ID:        newEntryID(),
		ParentID:  m.parentID(),
		Timestamp: now(),
		Provider:  provider,
		Model:     model,
	}
	m.entries = append(m.entries, entry)
	m.leafID = entry.ID
	return nil
}

func (m *Memory) AppendSessionInfo(name string) error {
	entry := Entry{
		Type:      EntrySessionInfo,
		ID:        newEntryID(),
		ParentID:  m.parentID(),
		Timestamp: now(),
		Name:      name,
	}
	m.entries = append(m.entries, entry)
	m.leafID = entry.ID
	m.name = name
	return nil
}

// AppendFileCheckpoint 为指定消息条目记录一份工作区快照；不改变当前 leaf 和上下文。
func (m *Memory) AppendFileCheckpoint(targetID string, details map[string]any) error {
	entry := Entry{
		Type:      EntryFileCheckpoint,
		ID:        newEntryID(),
		ParentID:  nil,
		Timestamp: now(),
		TargetID:  targetID,
		Details:   details,
	}
	m.entries = append(m.entries, entry)
	return nil
}

func (m *Memory) AppendLabel(targetID, label string) error {
	entry := Entry{
		Type:      EntryLabel,
		ID:        newEntryID(),
		ParentID:  m.parentID(),
		Timestamp: now(),
		TargetID:  targetID,
		Label:     label,
	}
	m.entries = append(m.entries, entry)
	m.leafID = entry.ID
	return nil
}

func (m *Memory) Entries() []Entry {
	return append([]Entry(nil), m.entries...)
}

func (m *Memory) PathEntries() []Entry {
	return pathEntries(m.entries, m.leafID)
}

func (m *Memory) LeafID() string {
	return m.leafID
}

func (m *Memory) Fork(entryID string) error {
	for _, entry := range m.entries {
		if entry.ID == entryID {
			m.leafID = entryID
			m.context = buildContextPath(m.entries, m.leafID)
			return nil
		}
	}
	return os.ErrNotExist
}

// ResetLeaf 把 leaf 移到所有条目之前，下一条消息将成为新的根。
func (m *Memory) ResetLeaf() {
	m.leafID = ""
	m.context = buildContextPath(m.entries, m.leafID)
}

func (m *Memory) Context() []ai.Message {
	return append([]ai.Message(nil), m.context...)
}

func (m *Memory) ID() string { return m.id }

func (m *Memory) Label() string { return "none" }

func (m *Memory) Name() string { return m.name }

func (m *Memory) Path() string { return "" }

func (m *Memory) MessageCount() int {
	count := 0
	for _, entry := range m.PathEntries() {
		if entry.Type == EntryMessage {
			count++
		}
	}
	return count
}

func (m *Memory) New() error {
	id, _ := newSessionID()
	m.id = id
	m.entries = nil
	m.context = nil
	m.leafID = ""
	m.name = ""
	return nil
}

func (m *Memory) Close() error { return nil }

func (m *Memory) parentID() *string {
	if m.leafID == "" {
		return nil
	}
	id := m.leafID
	return &id
}
