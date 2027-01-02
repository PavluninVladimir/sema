import {semaEditor} from './sema.js'
import {formats,blocks,insertion,replacement,samples,parseXML} from './diagrams.js'

const bytes=s=>new TextEncoder().encode(s).length
export const processKey=p=>'sema_'+p.PageID+'_'+p.ProcessID
export function processJump(processes,trail,key,own){
 const hits=processes.filter(p=>processKey(p)===key)
 if(hits.length!==1)return
 const history=key===trail.at(-1)?trail.slice(0,-1):own?[...trail,own]:trail
 return {id:hits[0].PageID,processKey:key,history}
}
export function atOffset(body,offset){
 if(!Number.isSafeInteger(offset)||offset<0||offset>bytes(body))return
 const raw=new TextEncoder().encode(body)
 if((raw[offset]&192)===128)return
 const prefix=new TextDecoder('utf-8',{ignoreBOM:true}).decode(raw.slice(0,offset))
 return blocks(body.replace(/\r\n?/g,'\n')).find(b=>b.from===prefix.replace(/\r\n?/g,'\n').length)
}
export function prepare(body,kind,pos,item){
 const template=item?null:insertion(body,pos,kind)
 if(!item&&!template)return
 const from=item?.from??template.selection.anchor
 const source=item?.code??samples.get(kind)
 if(template)pos=template.changes.from
 const base=item?body:body.slice(0,pos)+template.changes.insert+body.slice(pos)
 const limit=128*1024
 return {limit,source,change(raw){
   if(typeof raw!=='string')return
   const code=raw.replace(/\r\n?/g,'\n').trimEnd()
   if(bytes(code)>limit)return
   const patch=replacement(base,{from,kind,code:source},code)
   if(!patch||item)return patch
   return {from:pos,insert:base.slice(pos,from)+code+base.slice(patch.to,base.length-(body.length-pos))}
 }}
}
function ownKey(id,xml){
 try{
   const process=parseXML(xml).getElementsByTagNameNS('*','process')[0]
   if(process?.id)return processKey({PageID:id,ProcessID:process.id})
 }catch{}
}
export function canvas({page,p,body,kind,pos,item,processes,back,apply}){
 const plan=prepare(body,kind,pos,item)
 if(!plan)return
 const dialog=document.createElement('dialog'),status=document.createElement('p')
 dialog.className='wk-canvas'
 dialog.setAttribute('aria-label',formats.get(kind))
 const close=document.createElement('button')
 close.className='wk-button';close.textContent='Закрыть';close.onclick=()=>dialog.close()
 status.setAttribute('role','status')
 dialog.append(status,close)
 page.append(dialog)
 dialog.showModal()
 dialog.oncancel=e=>e.preventDefault()
 function error(message){
   status.textContent=message
   status.hidden=close.hidden=false
 }
 if(plan.limit<1){error('В документе недостаточно места для схемы.');dialog.onclose=()=>dialog.remove();return}
 let raw=plan.source
 if(!item&&kind==='bpmn')raw=raw.replace('Process_1','Process_'+Array.from(crypto.getRandomValues(new Uint32Array(3))).join('_'))
 if(!item&&kind==='sema')raw=raw.replace('sema-new','sema-'+Array.from(crypto.getRandomValues(new Uint32Array(3))).join('-'))
 const own=kind==='bpmn'?ownKey(p.ID,raw):null
 const catalog=kind==='bpmn'?processes.filter(v=>processKey(v)!==own).map(v=>({
   key:processKey(v),title:v.Title,project:v.Project,name:v.Name,xml:v.XML,back:back===processKey(v)
 })):[]
 function save(data,target){
   const change=plan.change(data)
   if(!change||!apply(change,target,kind==='bpmn'?ownKey(p.ID,data):null)){
     error('Не удалось вставить схему. Проверьте размер и версию страницы.')
     return
   }
   dialog.close()
 }
 if(kind==='sema'){
   dialog.classList.add('wk-sema')
   status.hidden=close.hidden=true
   semaEditor(dialog,raw,plan.limit,save)
   dialog.onclose=()=>dialog.remove()
   return
 }
 const frame=document.createElement('iframe'),channel=new MessageChannel()
 frame.title=formats.get(kind)
 frame.setAttribute('sandbox','allow-scripts')
 frame.src='/diagram-modules/'+kind+'/index.html'
 status.textContent='Открываю '+frame.title+'…'
 const timeout=setTimeout(()=>error('Редактор не ответил. Закройте окно и повторите попытку.'),20000)
 frame.onload=()=>{
   if(!dialog.open)return
   frame.onload=null
   frame.contentWindow.postMessage({type:'sema-open',raw,limit:plan.limit,processes:catalog},'*',[channel.port2])
 }
 channel.port1.onmessage=({data})=>{
   if(!dialog.open||!page.isConnected)return
   clearTimeout(timeout)
   if(data?.type==='ready'){status.hidden=close.hidden=true;return}
   if(data?.type==='cancel')dialog.close()
   else if(data?.type==='save'&&(!data.target||catalog.some(v=>v.key===data.target)))save(data.data,data.target)
   else error(data?.message||'Не удалось открыть схему.')
 }
 dialog.onclose=()=>{clearTimeout(timeout);channel.port1.close();channel.port2.close();dialog.remove()}
 dialog.append(frame)
}
