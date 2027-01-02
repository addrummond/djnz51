const vscode = require('vscode')
const { LanguageClient } = require('vscode-languageclient/node')
const fs = require('node:fs')
const path = require('node:path')

const configNames = ['.djnz51.local.toml', 'djnz51.toml', '.djnz51.toml']

function gitConfig(root) {
  const git = path.join(root, '.git')
  try {
    const stat = fs.statSync(git)
    if (stat.isDirectory()) return path.join(git, 'djnz51.toml')
    if (!stat.isFile() || stat.size > 32768) return
    const match = /^gitdir: ([^\r\n]+)\r?\n?$/.exec(fs.readFileSync(git, 'utf8'))
    if (match) return path.resolve(root, match[1], 'djnz51.toml')
  } catch {
    // The folder may have no Git metadata.
  }
}

let client
let watchers = []
let pending = Promise.resolve()

async function stop() {
  for (const watcher of watchers) watcher.dispose()
  watchers = []
  await client?.dispose()
  client = undefined
}

async function configure(command) {
  await stop()
  const gitConfigs = new Set()
  const folders = (vscode.workspace.workspaceFolders || []).filter((f) => {
    if (f.uri.scheme !== 'file') return false
    const root = f.uri.fsPath
    const git = gitConfig(root)
    const configured = (git && fs.existsSync(git)) || configNames.some((n) => fs.existsSync(path.join(root, n)))
    if (configured && git) gitConfigs.add(git)
    return configured
  })
  if (!folders.length) return

  // One client sees shared headers and registers exactly one provider even
  // when a workspace folder is inside another. LSP patterns take URI strings.
  const roots = new Set(folders.map((f) => f.uri.toString()))
  const documentSelector = folders.flatMap((f) => {
    const baseUri = f.uri.toString()
    const pattern = { baseUri, pattern: '**/*.[ch]' }
    return [
      { scheme: 'file', pattern },
      { scheme: 'untitled', pattern },
      ...configNames.map((name) => ({ scheme: 'file', pattern: { baseUri, pattern: '**/' + name } })),
    ]
  })
  // Linked worktree metadata can live outside the workspace.
  for (const config of gitConfigs) {
    const dir = vscode.Uri.file(path.dirname(config))
    const baseUri = dir.toString()
    watchers.push(vscode.workspace.createFileSystemWatcher(new vscode.RelativePattern(dir, 'djnz51.toml')))
    documentSelector.push({ scheme: 'file', pattern: { baseUri, pattern: 'djnz51.toml' } })
  }
  // The server opens embedded headers as read-only, content-addressed files.
  const cachedHeader = { scheme: 'file', pattern: '**/djnz51-lsp/headers/*/*.h' }
  documentSelector.push(cachedHeader)
  const middleware = {
    async didOpen(doc, next) {
      // A nested workspace folder can opt out even under a configured root.
      const owner = vscode.workspace.getWorkspaceFolder(doc.uri.with({ scheme: 'file' }))
      if (
        (owner && roots.has(owner.uri.toString())) ||
        gitConfigs.has(doc.uri.fsPath) ||
        vscode.languages.match(cachedHeader, doc)
      )
        await next(doc)
    },
  }
  client = new LanguageClient('djnz51', 'djnz51', { command }, {
    documentSelector, middleware, synchronize: { fileEvents: watchers },
  })
  await client.start()
}

function activate(context) {
  const command = vscode.workspace.getConfiguration('djnz51').get('serverPath')
  if (command !== 'djnz51-lsp' && !path.isAbsolute(command))
    throw Error('Set djnz51.serverPath to an absolute path')
  // Folder changes require new selectors. Serialize restarts so an old
  // client's shutdown cannot tear down its successor.
  function refresh() {
    const start = () => configure(command)
    pending = pending.then(start, start)
    return pending
  }
  context.subscriptions.push(vscode.workspace.onDidChangeWorkspaceFolders(refresh))
  return refresh()
}

async function deactivate() {
  try {
    await pending
  } finally {
    await stop()
  }
}
module.exports = { activate, deactivate }
