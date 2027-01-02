const v = require('vscode')
const path = require('node:path')
const fs = require('node:fs')
const assert = require('node:assert/strict')

function diagnostics(uri, expected) {
  return new Promise((resolve, reject) => {
    const sub = v.languages.onDidChangeDiagnostics(check)
    const timer = setTimeout(
      () =>
        finish(
          Error(
            'Expected ' +
              (expected || 'no djnz51 diagnostics') +
              ' in ' +
              uri.toString() +
              ' but got ' +
              JSON.stringify(v.languages.getDiagnostics(uri)),
          ),
        ),
      15000,
    )
    function finish(error) {
      clearTimeout(timer)
      sub.dispose()
      if (error) reject(error)
      else resolve()
    }
    function check() {
      const ds = v.languages.getDiagnostics(uri).filter((d) => d.source === 'djnz51')
      if (expected ? ds.some((d) => d.message.includes(expected)) : !ds.length) finish()
    }
    check()
  })
}
async function replace(doc, text) {
  const edit = new v.WorkspaceEdit()
  edit.replace(doc.uri, new v.Range(doc.positionAt(0), doc.positionAt(doc.getText().length)), text)
  assert(await v.workspace.applyEdit(edit))
  assert(doc.isDirty)
}
function plain(hovers) {
  return hovers
    .flatMap((h) => h.contents.map((c) => c.value || c))
    .join(' ')
    .replaceAll('\\', '')
    .replaceAll('&nbsp;', ' ')
}
async function multiRoot() {
  const folders = v.workspace.workspaceFolders
  assert.equal(folders.length, 5)
  // All five buffers have the same filename and contents. The target
  // predefine and pointer width must both come from the owning folder.
  const docs = await Promise.all(
    folders.map((f) => v.workspace.openTextDocument(v.Uri.joinPath(f.uri, 'main.c'))),
  )
  await Promise.all(
    ['BB3', 'SB1', 'SB1'].map((part, i) => diagnostics(docs[i].uri, part)),
  )
  for (const [i, doc] of docs.entries()) {
    const hovers = await v.commands.executeCommand(
      'vscode.executeHoverProvider',
      doc.uri,
      doc.positionAt(doc.getText().indexOf('ptr')),
    )
    const widths = plain(hovers || []).match(/\b(?:16|24)-bit/g) || []
    assert.deepEqual(widths, [['24-bit'], ['16-bit'], ['16-bit'], [], []][i], doc.uri.toString())
    const ds = v.languages.getDiagnostics(doc.uri).filter((d) => d.source === 'djnz51')
    assert.equal(ds.length, i < 3 ? 1 : 0)
  }
  const header = await v.workspace.openTextDocument(v.Uri.joinPath(folders[0].uri, 'shared.h'))
  await replace(docs[1], '#include "../multi/shared.h"\nint f(void){return SHARED;}\n')
  await diagnostics(docs[1].uri, null)
  await replace(header, '#define OTHER 2\n')
  await diagnostics(docs[1].uri, 'incompatible return expression')
  await replace(header, '#define SHARED 2\n')
  await diagnostics(docs[1].uri, null)
  for (const dirty of [header, docs[1]]) {
    await v.window.showTextDocument(dirty)
    await v.commands.executeCommand('workbench.action.revertAndCloseActiveEditor')
  }
  console.log('djnz51 isolated nested and sibling roots and tracked a shared unsaved header')
}
exports.run = async () => {
  const open = (name) =>
    v.workspace.openTextDocument(v.Uri.joinPath(v.workspace.workspaceFolders[0].uri, name))
  const doc = await open('main.c')
  await v.window.showTextDocument(doc)
  const extension = v.extensions.getExtension('djnz51-local.djnz51')
  assert(extension)
  if (process.env.VSIX) {
    const installRoot = v.workspace.workspaceFolders[0].uri.fsPath + '-extensions'
    assert.equal(path.dirname(extension.extensionPath), installRoot)
  }
  for (const name of ['.djnz51.local.toml', '.git/djnz51.toml', 'djnz51.toml', '.djnz51.toml']) {
    assert(extension.packageJSON.activationEvents.includes('workspaceContains:' + name))
  }
  if (process.env.MODE === 'plain') {
    assert(!extension.isActive)
    console.log('djnz51 inactive in unrelated C workspace')
    return
  }
  if (process.env.MODE === 'multi') return multiRoot()
  if (process.env.MODE === 'worktree') {
    await replace(doc, '#ifdef __EFM8SB1__\n#error SB1\n#else\n#error BB3\n#endif\n')
    await diagnostics(doc.uri, 'SB1')
    const gitConfig = v.Uri.file(path.join(path.dirname(doc.uri.fsPath) + '-metadata', 'djnz51.toml'))
    await v.workspace.fs.writeFile(gitConfig, Buffer.from('target="efm8bb3"\n'))
    await diagnostics(doc.uri, 'BB3')
    const local = v.Uri.joinPath(v.workspace.workspaceFolders[0].uri, '.djnz51.local.toml')
    await v.workspace.fs.writeFile(local, Buffer.from('target="efm8sb1"\n'))
    await diagnostics(doc.uri, 'SB1')
    await v.workspace.fs.delete(local)
    await diagnostics(doc.uri, 'BB3')
    await v.commands.executeCommand('workbench.action.revertAndCloseActiveEditor')
    console.log('djnz51 tracked the external gitdir and local override')
    return
  }
  const good = doc.getText()
  await replace(doc, good.replace('VALUE', 'missing_value'))
  await diagnostics(doc.uri, 'invalid expression')
  assert(extension.isActive)
  await replace(doc, good + '\n')
  await diagnostics(doc.uri, null)
  const header = await open('value.h')
  const original = header.getText()
  await replace(header, original.replace('VALUE', 'OTHER'))
  await diagnostics(doc.uri, 'invalid expression')
  await replace(header, original + '\n')
  await diagnostics(doc.uri, null)
  const defs = await v.commands.executeCommand(
    'vscode.executeDefinitionProvider',
    doc.uri,
    doc.positionAt(good.indexOf('consume')),
  )
  const implementation = defs.find((d) => (d.uri || d.targetUri).path.endsWith('/device.c'))
  assert(implementation)
  const sourceDoc = await v.workspace.openTextDocument(
    implementation.uri || implementation.targetUri,
  )
  assert.match(
    sourceDoc.lineAt((implementation.range || implementation.targetSelectionRange).start.line).text,
    /void consume.*\{/,
  )
  const macro = await v.commands.executeCommand(
    'vscode.executeDefinitionProvider',
    doc.uri,
    doc.positionAt(good.indexOf('VALUE')),
  )
  assert(macro.some((d) => (d.uri || d.targetUri).toString() === header.uri.toString()))
  const symbols = await v.commands.executeCommand('vscode.executeDocumentSymbolProvider', doc.uri)
  assert(symbols.some((s) => s.name === 'main'))
  async function provider(command, source, needle, advance = 0) {
    await replace(doc, source)
    const index = source.lastIndexOf(needle)
    assert(index >= 0)
    return v.commands.executeCommand(
      'vscode.execute' + command + 'Provider',
      doc.uri,
      doc.positionAt(index + advance),
    )
  }
  const newFile = v.Uri.joinPath(v.workspace.workspaceFolders[0].uri, 'new header.h')
  const caller = '#include "new header.h"\nint word = BEFORE_SAVE;\n'
  await replace(doc, caller)
  await diagnostics(doc.uri, 'include "new header.h" not found')
  const fresh = await v.workspace.openTextDocument(newFile.with({ scheme: 'untitled' }))
  assert(fresh.isUntitled)
  await replace(fresh, '#define BEFORE_SAVE 7\n')
  await diagnostics(doc.uri, null)
  const freshDefs = await v.commands.executeCommand(
    'vscode.executeDefinitionProvider',
    doc.uri,
    doc.positionAt(caller.indexOf('BEFORE_SAVE')),
  )
  assert(freshDefs.some((d) => (d.uri || d.targetUri).toString() === fresh.uri.toString()))
  const partial = caller.replace('new header.h', 'new h')
  const files = await provider('CompletionItem', partial, 'new h', 5)
  const suggestion = files.items.find((i) => (i.label.label || i.label) === 'new header.h')
  assert(suggestion)
  const range = suggestion.range.replacing || suggestion.range
  assert.equal(doc.getText(range), 'new h')
  await diagnostics(doc.uri, 'include "new h" not found')
  const apply = new v.WorkspaceEdit()
  apply.replace(doc.uri, range, suggestion.insertText)
  assert(await v.workspace.applyEdit(apply))
  assert.equal(doc.getText(), caller)
  await diagnostics(doc.uri, null)
  assert(!fs.existsSync(newFile.fsPath))
  await v.window.showTextDocument(fresh)
  await v.commands.executeCommand('workbench.action.revertAndCloseActiveEditor')
  await diagnostics(doc.uri, 'include "new header.h" not found')
  console.log('djnz51 used a named untitled header before first save and removed it on close')
  const program =
    '#include <stdio.h>\n#include <stdint.h>\nuint16_t ticks;\nvoid main(void) { printf("ok"); }\n'
  const printf = await provider('Definition', program, 'printf')
  const target = printf.find((d) => (d.uri || d.targetUri).scheme === 'file')
  assert(target)
  assert.match((target.uri || target.targetUri).path, /\/djnz51-lsp\/headers\/[0-9a-f]{64}\//)
  const embedded = await v.workspace.openTextDocument(target.uri || target.targetUri)
  assert.notEqual(embedded.uri.toString(), doc.uri.toString())
  assert.match(
    embedded.lineAt((target.range || target.targetSelectionRange).start.line).text,
    /\bprintf\b/,
  )
  const callSite = embedded.positionAt(embedded.getText().indexOf('vprintf('))
  const nested = await v.commands.executeCommand('vscode.executeDefinitionProvider', embedded.uri, callSite)
  const format = nested.find((d) => (d.uri || d.targetUri).path.endsWith('/format.h'))
  assert(format, 'vprintf in the cached stdio.h should resolve to format.h')
  const impl = await v.workspace.openTextDocument(format.uri || format.targetUri)
  const start = (format.range || format.targetSelectionRange).start
  assert.match(impl.lineAt(start.line).text, /int vprintf\(/)
  assert.match(plain(await v.commands.executeCommand('vscode.executeHoverProvider', impl.uri, start)), /vprintf/)
  const hover = await provider('Hover', program + '\n', 'ticks')
  assert.match(plain(hover), /unsigned int ticks[\s\S]*16-bit/)
  const device = '#include <device.h>\nvoid main(void) { TMR2CN0 = 0; }\n'
  assert.match(plain(await provider('Hover', device, 'TMR2CN0')), /SFR 0xC8/)
  const bit = device.replace('TMR2CN0', 'TMR2CN0_TR2')
  assert.match(plain(await provider('Hover', bit, 'TMR2CN0_TR2')), /TMR2CN0 .*bit 2.*0x04/)
  const call =
    'int inner(int x,int y);\nint outer(int first,int second);\nvoid main(void){outer(inner(1,2),'
  const help = await provider('SignatureHelp', call, ',', 1)
  assert.match(help.signatures[help.activeSignature || 0].label, /outer/)
  assert.equal(
    help.signatures[help.activeSignature || 0].activeParameter ?? help.activeParameter,
    1,
  )
  const prefix = 'TMR2CN0_'
  const list = await provider(
    'CompletionItem',
    '#include <device.h>\nvoid main(void){' + prefix,
    prefix,
    prefix.length,
  )
  const labels = (result) => result.items.map((i) => i.label.label || i.label)
  for (const name of ['TMR2CN0_TR2', 'TMR2CN0_TF2H']) assert(labels(list).includes(name))
  const testPart =
    '#include <device.h>\n#ifdef __EFM8BB3__\n#error confirmed_BB3\n#else\n#error confirmed_SB1\n#endif\n'
  const config = v.Uri.joinPath(v.workspace.workspaceFolders[0].uri, 'djnz51.toml')
  for (const [part, wanted, wrong] of [
    ['BB3', 'TMR4CN0', 'PMU0CF'],
    ['SB1', 'PMU0CF', 'TMR4CN0'],
  ]) {
    if (part === 'BB3') {
      await replace(doc, testPart)
    } else {
      await replace(doc, testPart + '\n')
      await diagnostics(doc.uri, 'confirmed_BB3')
      // A watched configuration change alone must update this dirty document.
      await v.workspace.fs.writeFile(config, Buffer.from('target="efm8sb1"\nsources=["main.c"]\n'))
    }
    await diagnostics(doc.uri, 'confirmed_' + part)
    const source = '#include <device.h>\nvoid main(void){ }\n// ' + part
    const all = labels(await provider('CompletionItem', source, '{', 1))
    assert(all.includes(wanted), wanted)
    assert(!all.includes(wrong), wrong)
  }
  console.log('djnz51 diagnostics, dirty header, providers and watched target switch passed')
  await v.window.showTextDocument(header)
  await v.commands.executeCommand('workbench.action.revertAndCloseActiveEditor')
  await v.window.showTextDocument(doc)
  await v.commands.executeCommand('workbench.action.revertAndCloseActiveEditor')
}
