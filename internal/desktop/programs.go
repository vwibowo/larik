package desktop

import (
	"embed"
	"path"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

//go:embed assets/icons/*.svg assets/brands/*.svg
var assets embed.FS

var svgs = map[string]*ui.SVG{}

// icon returns an embedded SVG: "x" from the icons, "brand:git" from the
// brands.
func icon(name string) *ui.SVG {
	if s, ok := svgs[name]; ok {
		return s
	}
	file := "assets/icons/" + name + ".svg"
	if b, ok := strings.CutPrefix(name, "brand:"); ok {
		file = "assets/brands/" + b + ".svg"
	}
	data, err := assets.ReadFile(file)
	if err != nil {
		panic(err)
	}
	s := ui.MustParseSVG(data)
	svgs[name] = s
	return s
}

// program is how a program shows: its name, its glyph in headers, and the
// tile of tabs.
type program struct {
	Name string
	// Glyph is the icon of the pane's header, in the color of the text.
	Glyph string
	// TileBg and TileFg color the tile of the program in tabs; TileGlyph
	// is the glyph on it, Glyph when empty.
	TileBg, TileFg style.Color
	TileGlyph      string
	// TileBorder outlines light tiles.
	TileBorder bool
	// Shell is a shell at its prompt.
	Shell bool
}

var (
	shellTile = program{Glyph: "square-terminal", TileGlyph: "terminal", TileBg: style.Hex("#1d2420"), TileFg: style.Hex("#5fd38d"), Shell: true}
	emptyTile = program{Glyph: "larik", TileBg: style.Hex(larikIconBackground), TileFg: style.Hex(larikIconForeground)}

	programs = map[string]program{
		"larik":     {Name: "Larik", Glyph: "larik", TileBg: style.Hex(larikIconBackground), TileFg: style.Hex(larikIconForeground)},
		"codex":     {Name: "Codex", Glyph: "brand:openai", TileBg: style.Hex("#f7f7f7"), TileFg: style.Hex("#1a1a1a"), TileBorder: true},
		"claude":    {Name: "Claude Code", Glyph: "brand:claude", TileBg: style.Hex("#d97757"), TileFg: style.Hex("#ffffff")},
		"node":      {Name: "Node", Glyph: "node-hex", TileBg: style.Hex("#5fa04e"), TileFg: style.Hex("#ffffff"), TileGlyph: "brand:nodedotjs"},
		"bun":       {Name: "Bun", Glyph: "brand:bun", TileBg: style.Hex("#fbf0df"), TileFg: style.Hex("#3b2a20"), TileBorder: true},
		"deno":      {Name: "Deno", Glyph: "brand:deno", TileBg: style.Hex("#1b1b1b"), TileFg: style.Hex("#ffffff")},
		"python":    {Name: "Python", Glyph: "brand:python", TileBg: style.Hex("#3776ab"), TileFg: style.Hex("#ffd43b")},
		"lazygit":   {Name: "Git Changes", Glyph: "plus-minus-circle", TileBg: style.Hex("#3f8f4f"), TileFg: style.Hex("#ffffff"), TileGlyph: "diff"},
		"tig":       {Name: "Git Log", Glyph: "git-branch", TileBg: style.Hex("#f05032"), TileFg: style.Hex("#ffffff")},
		"git":       {Name: "Git", Glyph: "brand:git", TileBg: style.Hex("#f05032"), TileFg: style.Hex("#ffffff")},
		"vim":       {Name: "Vim", Glyph: "brand:vim", TileBg: style.Hex("#019733"), TileFg: style.Hex("#ffffff")},
		"nvim":      {Name: "Neovim", Glyph: "brand:neovim", TileBg: style.Hex("#2b7a3d"), TileFg: style.Hex("#ffffff")},
		"hx":        {Name: "Helix", Glyph: "brand:helix", TileBg: style.Hex("#281733"), TileFg: style.Hex("#c7a3f5")},
		"emacs":     {Name: "Emacs", Glyph: "brand:gnuemacs", TileBg: style.Hex("#7f5ab6"), TileFg: style.Hex("#ffffff")},
		"htop":      {Name: "Activity", Glyph: "activity", TileBg: style.Hex("#1f6f43"), TileFg: style.Hex("#a7f3c4")},
		"btop":      {Name: "Activity", Glyph: "activity", TileBg: style.Hex("#1f6f43"), TileFg: style.Hex("#a7f3c4")},
		"top":       {Name: "Activity", Glyph: "activity", TileBg: style.Hex("#1f6f43"), TileFg: style.Hex("#a7f3c4")},
		"ssh":       {Name: "SSH", Glyph: "globe", TileBg: style.Hex("#5b4bd6"), TileFg: style.Hex("#ffffff")},
		"mosh":      {Name: "Mosh", Glyph: "globe", TileBg: style.Hex("#5b4bd6"), TileFg: style.Hex("#ffffff")},
		"docker":    {Name: "Docker", Glyph: "brand:docker", TileBg: style.Hex("#2496ed"), TileFg: style.Hex("#ffffff")},
		"go":        {Name: "Go", Glyph: "brand:go", TileBg: style.Hex("#00add8"), TileFg: style.Hex("#ffffff")},
		"cargo":     {Name: "Cargo", Glyph: "brand:rust", TileBg: style.Hex("#2b2b2b"), TileFg: style.Hex("#f4a261")},
		"rustc":     {Name: "Rust", Glyph: "brand:rust", TileBg: style.Hex("#2b2b2b"), TileFg: style.Hex("#f4a261")},
		"npm":       {Name: "npm", Glyph: "brand:npm", TileBg: style.Hex("#cb3837"), TileFg: style.Hex("#ffffff")},
		"pnpm":      {Name: "pnpm", Glyph: "brand:pnpm", TileBg: style.Hex("#f69220"), TileFg: style.Hex("#ffffff")},
		"yarn":      {Name: "Yarn", Glyph: "brand:yarn", TileBg: style.Hex("#2c8ebb"), TileFg: style.Hex("#ffffff")},
		"ruby":      {Name: "Ruby", Glyph: "brand:ruby", TileBg: style.Hex("#cc342d"), TileFg: style.Hex("#ffffff")},
		"irb":       {Name: "Ruby", Glyph: "brand:ruby", TileBg: style.Hex("#cc342d"), TileFg: style.Hex("#ffffff")},
		"lua":       {Name: "Lua", Glyph: "brand:lua", TileBg: style.Hex("#2c2d72"), TileFg: style.Hex("#ffffff")},
		"php":       {Name: "PHP", Glyph: "brand:php", TileBg: style.Hex("#777bb4"), TileFg: style.Hex("#ffffff")},
		"psql":      {Name: "PostgreSQL", Glyph: "brand:postgresql", TileBg: style.Hex("#336791"), TileFg: style.Hex("#ffffff")},
		"mysql":     {Name: "MySQL", Glyph: "brand:mysql", TileBg: style.Hex("#00758f"), TileFg: style.Hex("#ffffff")},
		"redis-cli": {Name: "Redis", Glyph: "brand:redis", TileBg: style.Hex("#d82c20"), TileFg: style.Hex("#ffffff")},
		"tmux":      {Name: "tmux", Glyph: "brand:tmux", TileBg: style.Hex("#1bb91f"), TileFg: style.Hex("#ffffff")},
		"make":      {Name: "Make", Glyph: "cpu", TileBg: style.Hex("#6b7280"), TileFg: style.Hex("#ffffff")},
		"swift":     {Name: "Swift", Glyph: "brand:swift", TileBg: style.Hex("#f05138"), TileFg: style.Hex("#ffffff")},
		"kotlin":    {Name: "Kotlin", Glyph: "brand:kotlin", TileBg: style.Hex("#7f52ff"), TileFg: style.Hex("#ffffff")},
	}

	shells = map[string]bool{"zsh": true, "bash": true, "fish": true, "sh": true, "dash": true, "nu": true, "pwsh": true, "elvish": true, "xonsh": true, "tcsh": true, "csh": true, "ksh": true,
		"cmd": true, "powershell": true}
)

func init() {
	programs["python3"] = programs["python"]
	programs["ipython"] = programs["python"]
	programs["view"] = programs["vim"]
	programs["vi"] = programs["vim"]
	programs["less"] = program{Name: "Pager", Glyph: "file-code", TileBg: style.Hex("#475569"), TileFg: style.Hex("#ffffff")}
	programs["man"] = programs["less"]
}

// programOf returns how a program shows, by the name of its process.
func programOf(name string) program {
	name = strings.TrimPrefix(path.Base(name), "-")
	if p, ok := programs[strings.ToLower(name)]; ok {
		return p
	}
	if shells[name] {
		p := shellTile
		p.Name = name
		return p
	}
	// Any other program: its own name, on a tile of a color of its own.
	p := program{Name: name, Glyph: "square-terminal", TileGlyph: "terminal", TileFg: style.Hex("#ffffff")}
	p.TileBg = hashColor(name)
	return p
}

// hashColor picks a color for a name, the same every time.
func hashColor(s string) style.Color {
	palette := []string{"#6d5bd0", "#2f80ed", "#0f9d8a", "#d9822b", "#c2417d", "#3a7d44", "#8a5a44", "#4e5d94"}
	h := uint32(2166136261)
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= 16777619
	}
	return style.Hex(palette[h%uint32(len(palette))])
}
