package lsp

// The language-server table lives here rather than in the editor because two
// callers need it: the editor decides what to spawn for a file, and
// `dmed doctor` reports what the machine has. A second copy in the CLI would
// drift the first time a server is added — the same failure the [ai] preset
// paths were hoisted out of for.

// Server is one built-in language-server mapping.
type Server struct {
	Command    string
	Args       []string
	Language   string
	Extensions []string
	// Install is the command (or the page) that explains how to get the
	// binary. It is what a missing server says instead of only its name.
	Install string
}

// Servers lists the built-in mappings in table order. An extension appears
// once: the editor resolves a file by its extension, never by language.
func Servers() []Server {
	return []Server{
		{
			Command: "gopls", Language: "go", Extensions: []string{".go"},
			Install: "go install golang.org/x/tools/gopls@latest",
		},
		{
			Command: "pyright-langserver", Args: []string{"--stdio"}, Language: "python",
			Extensions: []string{".py"}, Install: "npm i -g pyright",
		},
		{
			Command: "typescript-language-server", Args: []string{"--stdio"}, Language: "typescript",
			Extensions: []string{".ts", ".mts", ".cts", ".tsx", ".js", ".mjs", ".jsx"},
			Install:    "npm i -g typescript-language-server typescript",
		},
		{
			Command: "rust-analyzer", Language: "rust", Extensions: []string{".rs"},
			Install: "rustup component add rust-analyzer",
		},
		{
			Command: "clangd", Language: "c", Extensions: []string{".c", ".h"},
			Install: "install LLVM (clangd ships with it): https://clangd.llvm.org/installation",
		},
		{
			Command: "clangd", Language: "cpp",
			Extensions: []string{".cpp", ".cc", ".cxx", ".c++", ".hpp", ".hh", ".hxx", ".h++"},
			Install:    "install LLVM (clangd ships with it): https://clangd.llvm.org/installation",
		},
		{
			Command: "lua-language-server", Language: "lua", Extensions: []string{".lua"},
			Install: "https://luals.github.io/#install",
		},
		{
			Command: "solargraph", Args: []string{"stdio"}, Language: "ruby",
			Extensions: []string{".rb"}, Install: "gem install solargraph",
		},
		{
			Command: "intelephense", Args: []string{"--stdio"}, Language: "php",
			Extensions: []string{".php"}, Install: "npm i -g intelephense",
		},
		{
			Command: "zls", Language: "zig", Extensions: []string{".zig"},
			Install: "https://github.com/zigtools/zls#installation",
		},
		{
			Command: "vscode-json-languageserver", Args: []string{"--stdio"}, Language: "json",
			Extensions: []string{".json"}, Install: "npm i -g vscode-langservers-extracted",
		},
		{
			Command: "yaml-language-server", Args: []string{"--stdio"}, Language: "yaml",
			Extensions: []string{".yaml", ".yml"}, Install: "npm i -g yaml-language-server",
		},
		{
			Command: "vscode-css-languageserver", Args: []string{"--stdio"}, Language: "css",
			Extensions: []string{".css", ".scss", ".less"},
			Install:    "npm i -g vscode-langservers-extracted",
		},
		{
			Command: "vscode-html-languageserver", Args: []string{"--stdio"}, Language: "html",
			Extensions: []string{".html"}, Install: "npm i -g vscode-langservers-extracted",
		},
	}
}

// ServerFor maps a file extension to its server command, arguments and
// language id. An empty command means no built-in support for that extension.
func ServerFor(ext string) (cmd string, args []string, langID string) {
	for _, s := range Servers() {
		for _, e := range s.Extensions {
			if e == ext {
				return s.Command, s.Args, s.Language
			}
		}
	}
	return "", nil, ""
}

// InstallFor returns the command that installs the given server binary, or ""
// when the table has no recipe for it.
func InstallFor(bin string) string {
	for _, s := range Servers() {
		if s.Command == bin {
			return s.Install
		}
	}
	return ""
}
