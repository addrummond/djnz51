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
        let configs = [
            ".djnz51.local.toml",
            ".git/djnz51.toml",
            "djnz51.toml",
            ".djnz51.toml",
        ];
        // Only the server can read a linked worktree's external Git directory.
        if !configs
            .iter()
            .any(|name| worktree.read_text_file(name).is_ok())
            && !worktree
                .read_text_file(".git")
                .is_ok_and(|s| s.starts_with("gitdir: "))
        {
            return Err("Open a worktree containing a djnz51 configuration".to_owned());
        }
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
