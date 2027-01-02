const vscode = require('vscode')
const { LanguageClient } = require('vscode-languageclient/node')
const fs = require('node:fs')
const path = require('node:path')

let client
let pending = Promise.resolve()

async function configure(command) {
  await client?.dispose()
  client = undefined
  const folders = (vscode.workspace.workspaceFolders || []).filter(
    (f) => f.uri.scheme === 'file' && fs.existsSync(path.join(f.uri.fsPath, 'djnz51.toml')),
  )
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
      { scheme: 'file', pattern: { baseUri, pattern: '**/djnz51.toml' } },
    ]
  })
  const middleware = {
    async didOpen(doc, next) {
      // A nested workspace folder can opt out even under a configured root.
      const owner = vscode.workspace.getWorkspaceFolder(doc.uri.with({ scheme: 'file' }))
      if (owner && roots.has(owner.uri.toString())) await next(doc)
    },
  }
  client = new LanguageClient('djnz51', 'djnz51', { command }, { documentSelector, middleware })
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
    await client?.dispose()
  }
}
module.exports = { activate, deactivate }
