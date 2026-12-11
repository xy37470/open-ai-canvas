//go:build !unix

package runtime

import "os"

// Unknown process liveness is treated as active; do not reclaim another owner's directory.
func runtimeProcessAlive(int) bool                 { return true }
func directoryOwnedByCurrentUser(os.FileInfo) bool { return true }

// Windows 的 FileMode 不承载 ACL，目录权限位恒为 0777，无法据此判断私有性；
// 运行目录建在服务账号自己的临时目录下，默认 ACL 已按用户隔离。
func privateAgentDirectory(os.FileInfo) bool { return true }
func privateAgentFile(os.FileInfo) bool      { return true }
