// Run after `npm run build` in project-knowledge-desk/editors/excalidraw.
// Optionally pass the path to the Desk dist/ directory as the first argument.
import {createHash} from 'node:crypto';
import {copyFile,mkdir,readFile,writeFile} from 'node:fs/promises';
import {dirname,join,resolve} from 'node:path';
import {fileURLToPath} from 'node:url';
import {Script} from 'node:vm';

const here=fileURLToPath(new URL('.',import.meta.url));
const dist=process.argv[2]?resolve(process.argv[2]):resolve(here,'../../../../../project-knowledge-desk/editors/excalidraw/dist');
const output=resolve(here,'../static/diagram-modules');

// Embedded in each classic script. A sandboxed frame has an opaque origin,
// so reply exclusively over the dedicated port, never via window.postMessage.
function installFrameBridge(){
  let port,observer,timeout,finished=false;
  const save=document.getElementById('save');
  const status=document.getElementById('status');
  function stopWatching(){
    observer?.disconnect();
    clearTimeout(timeout);
  }
  function finish(message){
    if(finished||!port)return;
    finished=true;
    stopWatching();
    port.postMessage(message);
    port.close();
  }
  function error(message){
    finish({type:'error',message:message||'Не удалось открыть редактор.'});
  }
  function checkOpening(){
    if(!save.disabled)stopWatching();
    else if(status.classList.contains('error'))error(status.textContent);
  }
  async function receive(event){
    if(window.parent===window||event.source!==window.parent||port||
      event.data?.type!=='sema-open'||!event.ports?.[0])return;
    window.removeEventListener('message',receive);
    port=event.ports[0];
    port.postMessage({type:'ready'});
    const {raw,limit=131050,processes=[]}=event.data;
    if(typeof raw!=='string'||!Number.isSafeInteger(limit)||limit<0||!Array.isArray(processes)){
      error('Проверьте данные для открытия редактора.');
      return;
    }
    window.semaLimit=limit;
    window.semaProcesses=processes;
    try{
      if(typeof window.semaOpen!=='function')throw Error('Модуль редактора не загрузился.');
      observer=new MutationObserver(checkOpening);
      observer.observe(save,{attributes:true,attributeFilter:['disabled']});
      observer.observe(status,{childList:true,subtree:true,attributes:true,attributeFilter:['class']});
      timeout=setTimeout(()=>error('Редактор не успел открыть документ.'),30000);
      const accepted=await window.semaOpen(raw);
      if(accepted===false)error(status.textContent);
      else checkOpening();
    }catch(cause){error(cause?.message);}
  }
  window.addEventListener('message',receive);
  // No navigation from links in model labels or third-party UI.
  document.addEventListener('click',event=>{
    if(event.target.closest?.('a[href]'))event.preventDefault();
  },true);
  return {postMessage(message){
    if(message?.type==='cancel')finish({type:'cancel'});
    else if(message?.type==='save'&&typeof message.data==='string'){
      const {data,target}=message;
      if(typeof target==='string'&&!window.semaProcesses.some(p=>p?.key===target)){
        throw Error('Связанный процесс недоступен.');
      }
      finish({type:'save',data,...(typeof target==='string'?{target}:{})});
    }else error('Неизвестный ответ редактора.');
  }};
}

// The Desk build preserves inline notices and the complete bpmn.io notice.
// Keep the other runtime notices with the copied assets even if dist/ is
// supplied alone, without the original npm installation.
const mit=`Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.`;
const notices={
  swagger:`yaml (ISC)
Copyright Eemeli Aro <eemeli@gmail.com>

Permission to use, copy, modify, and/or distribute this software for any purpose
with or without fee is hereby granted, provided that the above copyright notice
and this permission notice appear in all copies.

THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES WITH
REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF MERCHANTABILITY AND
FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR ANY SPECIAL, DIRECT,
INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES WHATSOEVER RESULTING FROM LOSS
OF USE, DATA OR PROFITS, WHETHER IN AN ACTION OF CONTRACT, NEGLIGENCE OR OTHER
TORTIOUS ACTION, ARISING OUT OF OR IN CONNECTION WITH THE USE OR PERFORMANCE OF
THIS SOFTWARE.`,
  bpmn:`bpmn-js-token-simulation, diagram-js, bpmn-moddle and bpmn-auto-layout (MIT)
Copyright (c) 2014-present Camunda Services GmbH
Copyright (c) 2014 camunda Services GmbH
${mit}`,
  excalidraw:`Excalidraw (MIT)
React and React DOM (MIT)
Copyright (c) Facebook, Inc. and its affiliates.
${mit}`
};

async function convert(name){
  const folder=join(output,name);
  const input=join(dist,name==='excalidraw'?'':name,'index.html');
  const source=await readFile(input,'utf8');
  const scripts=[...source.matchAll(/<script>([\s\S]*?)<\/script>/gi)];
  const styles=[...source.slice(0,source.indexOf('</head>')).matchAll(/<style>([\s\S]*?)<\/style>/gi)];
  const script=scripts[0]?.[1],css=styles[0]?.[1];
  if(scripts.length!==1||styles.length!==1||!css||!script)throw Error('Неожиданный формат '+input);
  const hash=createHash('sha256').update(script).digest('base64');
  if(!source.includes("script-src 'sha256-"+hash+"'"))throw Error('Неверная подпись сценария '+name);
  const native='window.webkit?.messageHandlers?.sema';
  if(script.split(native).length!==2)throw Error('Изменился формат моста Desk в '+name);
  const js='/*!\n'+notices[name]+'\n*/\n(()=>{\nconst semaFrameBridge=('+installFrameBridge.toString()+')();\n'+
    script.replace(native,'semaFrameBridge')+'\n})();\n';
  new Script(js,{filename:name+'/editor.js'});
  // The HTTP handler owns CSP. Do not retain the Desk hash for the inline script.
  const html=source.replace(/<meta http-equiv="Content-Security-Policy"[^>]*>\s*/i,'')
    .replace(scripts[0][0],'<script src="./editor.js"></script>')
    .replace(styles[0][0],'<link rel="stylesheet" href="./editor.css">');
  if(/<script(?! src="\.\/editor\.js">)|<style>|\son\w+\s*=|Content-Security-Policy/i.test(html)){
    throw Error('Проверьте разметку и политику безопасности '+name);
  }
  await mkdir(folder,{recursive:true});
  if(name==='excalidraw'){
    const fonts=new Set((js+'\n'+css).match(/fonts\/[\w.-]+\/[\w.-]+\.woff2/g));
    if(!fonts.size)throw Error('В сборке Excalidraw не найдены шрифты.');
    for(const font of fonts){
      if(font.includes('..'))throw Error('Неверный путь к шрифту.');
      await mkdir(dirname(join(folder,font)),{recursive:true});
      await copyFile(join(dist,font),join(folder,font));
    }
  }
  await writeFile(join(folder,'editor.css'),css);
  await writeFile(join(folder,'editor.js'),js);
  await writeFile(join(folder,'index.html'),html);
  console.log(name+' · '+Buffer.byteLength(js)+' байт JS, '+Buffer.byteLength(css)+' байт CSS');
}

for(const name of ['bpmn','swagger','excalidraw'])await convert(name);
