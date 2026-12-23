package tools

import (
	"os"
	"path/filepath"
)

// writeFileAtomic 在目标文件所在目录写临时文件并 fsync 后原子重命名，
// 避免进程崩溃或被强杀时原文件已被截断成半份内容。
// 保留传入权限位、BOM 与 CRLF（由调用方在 data 中处理好），并保留指向目标的符号链接。
func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	target := path
	// 如果目标是符号链接，重命名真实目标文件而不是替换链接本身。
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		target = resolved
	}
	dir := filepath.Dir(target)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(target)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	committed := false
	defer func() {
		if !committed {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()

	if err := tmp.Chmod(mode.Perm()); err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, target); err != nil {
		return err
	}
	committed = true

	// 尽力同步目录项以防断电丢目录项；某些文件系统不支持目录 Sync，忽略其错误。
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}
