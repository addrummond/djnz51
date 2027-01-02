const { runTests, downloadAndUnzipVSCode, resolveCliArgsFromVSCodeExecutablePath } = require('@vscode/test-electron')
const fs = require('node:fs')
const path = require('node:path')
const os = require('node:os')
const { execFileSync } = require('node:child_process')

async function main() {
  const vscodeExecutablePath = await downloadAndUnzipVSCode('1.100.3')
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'djnz51 test '))
  try {
    for (const mode of ['plain', 'project']) {
      const folder = path.join(root, mode)
      fs.mkdirSync(folder)
      fs.writeFileSync(path.join(folder,'main.c'), '#include "value.h"\nvoid main(void) { consume(VALUE); }\n')
      fs.writeFileSync(path.join(folder,'value.h'), '#define VALUE 1\nvoid consume(int x);\n')
      if (mode === 'project') fs.writeFileSync(path.join(folder,'djnz51.toml'),
        'target = "efm8bb3"\nsources = ["main.c"]\n')
      const flags = ['--extensions-dir='+folder+'-extensions', '--user-data-dir='+folder+'-profile']
      let extensionDevelopmentPath = path.resolve(__dirname,'..')
      if (process.env.VSIX) {
        const [cli,...args] = resolveCliArgsFromVSCodeExecutablePath(vscodeExecutablePath)
        execFileSync(cli,[...args,...flags,'--install-extension',path.resolve(process.env.VSIX)],{stdio:'inherit',timeout:60000})
        extensionDevelopmentPath = folder+'-driver'
        fs.mkdirSync(extensionDevelopmentPath)
        fs.writeFileSync(path.join(extensionDevelopmentPath,'package.json'),JSON.stringify({
          name:'test-driver',publisher:'local',version:'1.0.0',engines:{vscode:'^1.96.0'},main:'./driver.js'
        }))
        fs.writeFileSync(path.join(extensionDevelopmentPath,'driver.js'),'exports.activate = () => {}')
      }
      await runTests({vscodeExecutablePath,extensionDevelopmentPath,
        extensionTestsPath:require.resolve('./suite'),extensionTestsEnv:{MODE:mode},
        launchArgs:[...flags,'--disable-workspace-trust','--skip-welcome','--disable-updates',folder]})
    }
  } finally { fs.rmSync(root,{recursive:true,force:true}) }
}
main().catch(e=>{console.error(e);process.exitCode=1})
