package builtin

import "embed"

// FS contains the built-in skill packages shipped with the backend.
//
// The Markdown packages live outside internal Go packages so they are easy to
// review and maintain as product content while remaining embedded in binaries.
//
// 除上游 curated 精选包外，本分支还保留自有内置技能目录（每个根目录一个技能包），
// 加载器按根目录枚举，因此这里整目录嵌入；embed.go/curated.go 等文件不会被当成技能包。
//
//go:embed all:*
var FS embed.FS
