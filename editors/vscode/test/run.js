const {
  downloadAndUnzipVSCode,
  resolveCliArgsFromVSCodeExecutablePath,
} = require('@vscode/test-electron')
const fs = require('node:fs')
const path = require('node:path')
const os = require('node:os')
const { execFileSync, spawn } = require('node:child_process')

async function main() {
  const vscodeExecutablePath = await downloadAndUnzipVSCode(process.env.VSCODE_VERSION || '1.151.1')
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'djnz51 test '))
  try {
    for (const mode of ['plain', 'project', 'multi', 'worktree']) {
      const folder = path.join(root, mode)
      fs.mkdirSync(folder)
      let workspace = folder
      if (mode === 'multi') {
        workspace = folder + '.code-workspace'
        const folders = [
          { path: folder },
          { path: path.join(root, 'sibling') },
          { path: path.join(folder, 'nested') },
          { path: path.join(root, 'unrelated') },
          { path: path.join(folder, 'unrelated') },
        ]
        for (const [i, entry] of folders.entries()) {
          fs.mkdirSync(entry.path, { recursive: true })
          fs.writeFileSync(
            path.join(entry.path, 'main.c'),
            'int *ptr;\n#ifdef __EFM8BB3__\n#error BB3\n#elif defined(__EFM8SB1__)\n#error SB1\n#endif\n',
          )
          const part = ['efm8bb3', 'efm8sb1', 'efm8sb1'][i]
          const config = ['.djnz51.toml', '.djnz51.local.toml', '.git/djnz51.toml'][i]
          if (i === 2) fs.mkdirSync(path.join(entry.path, '.git'))
          if (part) fs.writeFileSync(path.join(entry.path, config), 'target="' + part + '"\n')
        }
        fs.writeFileSync(path.join(folder, 'shared.h'), '#define SHARED 1\n')
        fs.writeFileSync(workspace, JSON.stringify({ folders }))
      } else {
        fs.writeFileSync(
          path.join(folder, 'main.c'),
          '#include "value.h"\nvoid main(void) { consume(VALUE); }\n',
        )
        fs.writeFileSync(path.join(folder, 'value.h'), '#define VALUE 1\nvoid consume(int x);\n')
        fs.writeFileSync(
          path.join(folder, 'device.c'),
          '#include "value.h"\nvoid consume(int x) { }\n',
        )
      }
      if (mode === 'worktree') {
        const git = folder + '-metadata'
        fs.mkdirSync(git)
        fs.writeFileSync(path.join(folder, '.git'), 'gitdir: ../worktree-metadata\n')
        fs.writeFileSync(path.join(git, 'djnz51.toml'), 'target="efm8sb1"\n')
      }
      if (mode === 'project')
        fs.writeFileSync(
          path.join(folder, 'djnz51.toml'),
          'target = "efm8bb3"\nsources = ["main.c", "device.c"]\n',
        )
      // These settings live only in the disposable profile. Verify the
      // machine override on the packaged run, and PATH in development.
      const settings = { 'chat.disableAIFeatures': true, 'telemetry.telemetryLevel': 'off' }
      if (process.env.VSIX && process.env.TEST_SERVER_PATH)
        settings['djnz51.serverPath'] = process.env.TEST_SERVER_PATH
      const user = path.join(folder + '-profile', 'User')
      fs.mkdirSync(user, { recursive: true })
      fs.writeFileSync(path.join(user, 'settings.json'), JSON.stringify(settings))
      const flags = [
        '--extensions-dir=' + folder + '-extensions',
        '--user-data-dir=' + folder + '-profile',
      ]
      let extensionDevelopmentPath = path.resolve(__dirname, '..')
      if (process.env.VSIX) {
        const [cli, ...args] = resolveCliArgsFromVSCodeExecutablePath(vscodeExecutablePath)
        execFileSync(
          cli,
          [...args, ...flags, '--install-extension', path.resolve(process.env.VSIX)],
          { stdio: 'inherit', timeout: 60000 },
        )
        extensionDevelopmentPath = folder + '-driver'
        fs.mkdirSync(extensionDevelopmentPath)
        fs.writeFileSync(
          path.join(extensionDevelopmentPath, 'package.json'),
          JSON.stringify({
            name: 'test-driver',
            publisher: 'local',
            version: '1.0.0',
            engines: { vscode: '^1.96.0' },
            main: './driver.js',
          }),
        )
        fs.writeFileSync(
          path.join(extensionDevelopmentPath, 'driver.js'),
          'exports.activate = () => {}',
        )
      }
      // Launch with explicit flags to keep Chromium's sandbox enabled.
      // Use the official distribution and test entry point directly.
      await new Promise((resolve, reject) => {
        const child = spawn(
          vscodeExecutablePath,
          [
            ...flags,
            '--disable-workspace-trust',
            '--skip-welcome',
            '--skip-release-notes',
            '--disable-updates',
            '--disable-gpu',
            '--disable-telemetry',
            '--extensionDevelopmentPath=' + extensionDevelopmentPath,
            '--extensionTestsPath=' + require.resolve('./suite'),
            workspace,
          ],
          {
            env: { ...process.env, MODE: mode },
            stdio: 'inherit',
            detached: process.platform !== 'win32',
          },
        )
        const timer = setTimeout(() => {
          if (process.platform === 'win32') child.kill()
          else process.kill(-child.pid, 'SIGKILL')
        }, 90000)
        child.on('error', (e) => {
          clearTimeout(timer)
          reject(e)
        })
        child.on('exit', (code, signal) => {
          clearTimeout(timer)
          if (code === 0) resolve()
          else reject(Error(mode + ' extension test failed with ' + (signal || code)))
        })
      })
    }
  } catch (error) {
    // Include activation failures and server stderr even on timeout.
    for (const file of fs.readdirSync(root, { recursive: true })) {
      if (!/(exthost|djnz51[^/]*)\.log$/i.test(file)) continue
      const content = fs.readFileSync(path.join(root, file), 'utf8')
      const lines = content.split('\n').filter((line) => /error|djnz51-local|djnz51-lsp/i.test(line))
      if (lines.length) console.error(file, lines.slice(-20).join('\n'))
    }
    throw error
  } finally {
    fs.rmSync(root, { recursive: true, force: true, maxRetries: 3 })
  }
}
main().catch((e) => {
  console.error(e)
  process.exitCode = 1
})
