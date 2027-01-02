import {build} from 'esbuild'
import {readFileSync,readdirSync} from 'node:fs'
const licenses=[]
const lock=JSON.parse(readFileSync('package-lock.json','utf8'))
for(const [path,pkg] of Object.entries(lock.packages)){
 if(!path||path.startsWith('node_modules/@esbuild/')||path==='node_modules/esbuild')continue
 const file=readdirSync(path).find(f=>/^licen[sc]e(\.md|\.txt)?$/i.test(f))
 if(!file)throw Error(path)
 licenses.push(path.slice(13)+' '+pkg.version+'\n'+readFileSync(path+'/'+file,'utf8'))
}
await build({entryPoints:['editor.js'],bundle:true,minify:true,outfile:'../static/wiki-editor.js',
 banner:{js:'/*!\n'+licenses.join('\n').replaceAll('*/','* /')+'\n*/'},legalComments:'inline'})
