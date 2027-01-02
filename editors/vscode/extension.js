const vscode = require('vscode')
const { LanguageClient } = require('vscode-languageclient/node')
const fs = require('node:fs')
const path = require('node:path')

const clients = new Map()
async function activate(context) {
  const command = vscode.workspace.getConfiguration('djnz51').get('serverPath')
  if (command !== 'djnz51-lsp' && !path.isAbsolute(command))
    throw Error('Set djnz51.serverPath to an absolute path')
  async function start(folder) {
    if (folder.uri.scheme !== 'file' || clients.has(folder) ||
        !fs.existsSync(path.join(folder.uri.fsPath, 'djnz51.toml'))) return
    const pattern = new vscode.RelativePattern(folder, '**/*.[ch]')
    const watcher = vscode.workspace.createFileSystemWatcher(
      new vscode.RelativePattern(folder, '**/{djnz51.toml,*.[ch]}'))
    context.subscriptions.push(watcher)
    const client = new LanguageClient('djnz51', 'djnz51', { command }, {
      workspaceFolder: folder,
      documentSelector: [{ scheme: 'file', pattern }, { scheme: 'file', pattern: new vscode.RelativePattern(folder, 'djnz51.toml') }],
      synchronize: { fileEvents: watcher }
    })
    clients.set(folder, client)
    await client.start()
  }
  context.subscriptions.push(vscode.workspace.onDidChangeWorkspaceFolders(async e => {
    for (const folder of e.removed) {
      await clients.get(folder)?.stop()
      clients.delete(folder)
    }
    await Promise.all(e.added.map(start))
  }))
  await Promise.all((vscode.workspace.workspaceFolders || []).map(start))
}
async function deactivate() {
  await Promise.all([...clients.values()].map(c => c.stop()))
  clients.clear()
}
module.exports = { activate, deactivate }
