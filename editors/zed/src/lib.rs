use zed_extension_api as zed;

struct Djnz51;

impl zed::Extension for Djnz51 {
    fn new() -> Self {
        Self
    }

    fn language_server_command(
        &mut self,
        _: &zed::LanguageServerId,
        worktree: &zed::Worktree,
    ) -> zed::Result<zed::Command> {
        worktree
            .read_text_file("djnz51.toml")
            .map_err(|_| "Open a worktree containing djnz51.toml".to_owned())?;
        let env = worktree.shell_env();
        let command = env
            .iter()
            .find(|(key, _)| key == "DJNZ51_LSP")
            .map(|(_, value)| value.clone())
            .or_else(|| worktree.which("djnz51-lsp"))
            .ok_or_else(|| "Install djnz51-lsp or set DJNZ51_LSP".to_owned())?;
        Ok(zed::Command {
            command,
            args: vec![],
            env,
        })
    }
}

zed::register_extension!(Djnz51);
