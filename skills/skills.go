// Package skills embeds the agent skills that setup installs next to the MCP server: one directory per skill,
// each with its SKILL.md.
package skills

import "embed"

// FS holds every skill directory of this folder.
//
//go:embed */SKILL.md
var FS embed.FS
