const v = require('vscode')
const assert = require('node:assert/strict')

function diagnostics(uri, expected) {
  return new Promise((resolve,reject)=>{
    const sub = v.languages.onDidChangeDiagnostics(check)
    const timer = setTimeout(()=>finish(Error(JSON.stringify(v.languages.getDiagnostics(uri)))),15000)
    function finish(error) {
      clearTimeout(timer)
      sub.dispose()
      if (error) reject(error)
      else resolve()
    }
    function check() {
      const ds = v.languages.getDiagnostics(uri).filter(d=>d.source==='djnz51')
      if (expected ? ds.some(d=>d.message.includes(expected)) : !ds.length) finish()
    }
    check()
  })
}
async function replace(doc,text) {
  const edit = new v.WorkspaceEdit()
  edit.replace(doc.uri,new v.Range(doc.positionAt(0),doc.positionAt(doc.getText().length)),text)
  assert(await v.workspace.applyEdit(edit))
  assert(doc.isDirty)
}
exports.run = async () => {
  const open = name=>v.workspace.openTextDocument(v.Uri.joinPath(v.workspace.workspaceFolders[0].uri,name))
  const doc = await open('main.c')
  await v.window.showTextDocument(doc)
  const extension = v.extensions.getExtension('djnz51-local.djnz51')
  assert(extension)
  if (process.env.MODE==='plain') return assert(!extension.isActive)
  const good = doc.getText()
  await replace(doc,good.replace('VALUE','missing_value'))
  await diagnostics(doc.uri,'invalid expression')
  assert(extension.isActive)
  await replace(doc,good+'\n')
  await diagnostics(doc.uri,null)
  const header = await open('value.h')
  const original = header.getText()
  await replace(header,original.replace('VALUE','OTHER'))
  await diagnostics(doc.uri,'invalid expression')
  await replace(header,original+'\n')
  await diagnostics(doc.uri,null)
  await v.window.showTextDocument(header)
  await v.commands.executeCommand('workbench.action.revertAndCloseActiveEditor')
  await v.window.showTextDocument(doc)
  await v.commands.executeCommand('workbench.action.revertAndCloseActiveEditor')
}
