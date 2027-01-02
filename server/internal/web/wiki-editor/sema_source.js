const fail=(line,message)=>{throw Error('Строка '+line+': '+message)}
const encoder=new TextEncoder()
const clean=text=>text.trim().replace(/^"(.*)"$/,'$1').replace(/<br\s*\/?>|\\n/gi,'\n')
const ident=value=>/^[\p{L}\p{N}_.-]{1,120}$/u.test(value)||value==='[*]'
const block=(id,text,x,y,width,height,shape='rectangle',extra={})=>({id,text,x,y,width,height,shape,...extra})
const edge=(id,from,to,text,points,extra={})=>({id,from,to,text,points,...extra})
export async function stableId(prefix,parts){
 const bytes=parts.map(part=>encoder.encode(part))
 const input=new Uint8Array(bytes.reduce((n,part)=>n+8+part.length,0)), view=new DataView(input.buffer)
 let at=0
 for(const part of bytes){view.setBigUint64(at,BigInt(part.length),true);input.set(part,at+8);at+=8+part.length}
 const hash=new Uint8Array(await globalThis.crypto.subtle.digest('SHA-256',input))
 return prefix+Array.from(hash.subarray(0,10),b=>b.toString(16).padStart(2,'0')).join('')
}
function wrap(text,width){
 const limit=Math.max(5,Math.floor((width-10)/9.5)),rows=[]
 let row=[]
 for(const word of text.trim().split(/\s+/u).filter(Boolean)){
   const chars=Array.from(word)
   if(row.length&&row.length+chars.length+1>limit)rows.push(row.join('')),row=[]
   if(row.length)row.push(' ')
   for(const c of chars){
     if(row.length===limit)rows.push(row.join('')),row=[]
     row.push(c)
   }
 }
 if(row.length)rows.push(row.join(''))
 return rows
}
function sequence(lines,id){
 const participants=[],lookup=new Map(),events=[],stack=[]
 let number=0,step=1
 function who(raw,line){
   const key=raw.trim()
   if(!/^[a-zA-Z0-9_-]{1,64}$/.test(key))fail(line,'Неверный идентификатор участника.')
   if(lookup.has(key))return lookup.get(key)
   if(participants.length>=32)fail(line,'Слишком много участников.')
   lookup.set(key,participants.length);participants.push({id:key,text:key});return participants.length-1
 }
 for(const [line,value] of lines){
   const [,token,rest='']=value.match(/^(\S+)(?:\s+(.*))?$/), name=token.toLowerCase()
   if(name==='participant'||name==='actor'){
     const m=rest.match(/^([\w-]+)(?:\s+as\s+(.+))?$/i)
     if(!m)fail(line,'Ожидалось participant A as Название.')
     const p=participants[who(m[1],line)]
     if(p.explicit)fail(line,'Этот участник уже объявлен.')
     p.text=clean(m[2]||m[1]);p.explicit=true
   }else if(name==='autonumber'){
     const ns=rest.split(/\s+/).filter(Boolean).map(Number)
     if(ns.length>2||ns.some(n=>!Number.isSafeInteger(n)||n<=0||n>0xffffffff))fail(line,'Неверные параметры autonumber.')
     number=ns[0]??1;step=ns[1]??1
   }else if(['alt','opt','loop','par','critical','break'].includes(name)){
     if(stack.length>=8)fail(line,'Слишком глубокая вложенность.')
     stack.push([name,line]);events.push({type:'open',kind:name,text:rest,line})
   }else if(['else','and','option'].includes(name)){
     if({else:'alt',and:'par',option:'critical'}[name]!==stack.at(-1)?.[0])fail(line,'Ветка не соответствует фрагменту.')
     events.push({type:'branch',text:rest||token,line})
   }else if(name==='end'){
     if(rest||!stack.length)fail(line,'Нет открытого фрагмента для end.')
     stack.pop();events.push({type:'end',line})
   }else if(name==='note'){
     const m=rest.match(/^(over|left\s+of|right\s+of)\s+([^:]+):\s*(.+)$/i)
     if(!m)fail(line,'Ожидалось Note over A, B: Подпись.')
     const names=m[2].split(','),mode=m[1].toLowerCase().split(/\s/)[0]
     if(names.length>(mode==='over'?2:1))fail(line,'Слишком много участников заметки.')
     const a=who(names[0],line),b=who(names[1]??names[0],line)
     events.push({type:'note',a,b,mode,text:m[3],line})
   }else{
     const m=value.match(/^([\w-]+?)\s*(-->>|->>|-->|->)\s*([\w-]+)\s*:\s*(.+)$/u)
     if(!m)fail(line,'Ожидалось A->>B: Сообщение.')
     events.push({type:'message',from:who(m[1],line),to:who(m[3],line),op:m[2],text:number?number+'. '+m[4]:m[4],line})
     if(number){number+=step;if(number>0xffffffff)fail(line,'Переполнилась нумерация сообщений.')}
   }
   if(events.length>300)fail(line,'Слишком много событий.')
 }
 if(stack.length)fail(stack.at(-1)[1],'Этот фрагмент не закрыт словом end.')
 if(!participants.length)fail(1,'Добавьте участника или сообщение.')
 const blocks=[],links=[],frames=[],lane=234,center=i=>132+i*lane,pid=i=>'seq-p-'+participants[i].id
 const right=center(participants.length-1)+146
 let y=81
 function labels(key,rows,x,y,width){
   rows.forEach((value,i)=>blocks.push(block(key+'-'+i,value,x,y+i*21,width,21,'text',{moveable:false})))
   return rows.length*21
 }
 events.forEach((event,i)=>{
   const key='seq-e-'+i
   if(event.type==='message'){
     const a=center(event.from),b=center(event.to),self=a===b
     const x=self?a+10:Math.min(a,b)+6,w=self?lane-26:Math.abs(a-b)-12,rows=wrap(event.text,w)
     const standalone=self||rows.length!==1
     y+=standalone?labels(key+'-label',rows,x,y,w)+3:25
     links.push(edge(key,pid(event.from),pid(event.to),standalone?'':event.text,self?[[a,y],[a+53,y],[a+53,y+28],[a,y+28]]:[[a,y],[b,y]],{arrow:event.op.endsWith('>>'),dashed:event.op.startsWith('--'),order:2000+i}))
     y+=self?43:23
   }else if(event.type==='note'){
     const [x,w]=event.mode==='left'?[center(event.a)-131,122]:event.mode==='right'?[center(event.a)+10,122]:
       [center(Math.min(event.a,event.b))-72,Math.abs(center(event.a)-center(event.b))+144]
     const rows=wrap(event.text,w-18),h=rows.length*21+16
     blocks.push(block(key+'-note','',x,y,w,h,'rectangle',{moveable:false}))
     labels(key+'-note-text',rows,x+8,y+8,w-16);y+=h+12
   }else if(event.type==='open'){
     const x=9+frames.length*13,w=right-x*2
     const frame=block(key+'-frame',event.kind,x,y,w,16,'frame',{moveable:false})
     blocks.push(frame);frames.push(frame)
     y+=Math.max(labels(key+'-frame-text',wrap(event.text,w-68),x+54,y+4,w-66),24)+12
   }else if(event.type==='branch'){
     const {x,width}=frames.at(-1)
     blocks.push(block(key+'-branch','',x,y,width,2,'line',{dashed:true,moveable:false}))
     y+=6+labels(key+'-branch-text',wrap(event.text,width-34),x+16,y+6,width-32)+10
   }else{
     const frame=frames.pop()
     y+=4;frame.height=y-frame.y;y+=10
   }
   if(y>11800)fail(event.line,'Слишком высокая последовательность.')
 })
 participants.forEach((p,i)=>blocks.push(block(pid(i),p.text,center(i)-93,10,186,y+56,'lifeline',{header:56,mirror:true,moveable:false,order:i})))
 blocks.forEach((b,i)=>{b.order??=100+i})
 return {version:1,id,blocks,links}
}
async function graph(lines,id,kind,direction){
 const nodes=new Map(),pending=[]
 let classBody
 function node(token,line,defaultShape){
   token=token.trim().replace(/;$/,'')
   const m=token.match(/^(?:(?:class|object|component|part|package|device|stereotype|actor|usecase|state)\s+)?([\p{L}\p{N}_.-]+|\[\*\])(?:\[([^]*)\]|\(([^]*)\)|\{([^]*)\})?$/u)
   if(!m||!ident(m[1]))fail(line,'Ожидался блок вида A[Подпись].')
   const [,key,rect,oval,diamond]=m
   const label=rect??oval??diamond
   if(!nodes.has(key))nodes.set(key,{key,text:key==='[*]'?'●':key,shape:key==='[*]'?'oval':defaultShape??'rectangle'})
   const result=nodes.get(key)
   if(label!==undefined){result.text=clean(label);result.shape=diamond!==undefined?'diamond':oval!==undefined?'oval':'rectangle'}
   if(nodes.size>220)fail(line,'Слишком много блоков.')
   return key
 }
 for(const [line,value] of lines){
   if(classBody){
     if(value==='}')classBody=null
     else nodes.get(classBody).text+='\n'+clean(value)
     continue
   }
   const decl=value.match(/^class\s+([^\s{]+)\s*\{$/i)
   if(decl){classBody=node(decl[1],line);continue}
   const state=value.match(/^([\p{L}\p{N}_.-]+)\s*:\s*(.+)$/u)
   if(state&&kind.startsWith('state')){nodes.get(node(state[1],line)).text=clean(state[2]);continue}
   const e=value.match(/^(.*?)\s*(<\|--|--\|>|\*--|o--|-->>|-->|->|\.\.>|--|<--)\s*(?:\|([^|]*)\|\s*)?([^:]+?)(?:\s*:\s*(.*))?$/u)
   if(e){const a=node(e[1],line),b=node(e[4],line);pending.push({a,b,text:clean(e[3]??e[5]??''),op:e[2]})}
   else node(value,line,/^(actor|usecase)\s/.test(value)?'oval':undefined)
 }
 if(classBody)fail(lines.at(-1)?.[0]??1,'Не закрыто описание класса.')
 if(!nodes.size)fail(1,'Добавьте хотя бы один блок.')
 const depth=new Map(),slots=new Map(),blocks=[],links=[],count=new Map()
 const horizontal=['LR','RL'].includes(direction)
 for(const {a,b} of pending)if(a!==b&&!depth.has(b))depth.set(b,(depth.get(a)??0)+1)
 for(const n of nodes.values()){
   const d=depth.get(n.key)??0,slot=slots.get(d)??0
   slots.set(d,slot+1);n.id=await stableId('n',[n.key])
   const [x,y]=horizontal?[d*230,slot*104]:[slot*220,d*112]
   blocks.push(block(n.id,n.text,['BT','RL'].includes(direction)?-x:x,direction==='BT'?-y:y,174,64,n.shape))
 }
 const byId=new Map(blocks.map(b=>[b.id,b]))
 for(const e of pending){
   const a=nodes.get(e.a).id,b=nodes.get(e.b).id,pair=a+'\n'+b,n=count.get(pair)??0
   count.set(pair,n+1)
   const left=byId.get(a),right=byId.get(b),ca=[left.x+87,left.y+32],cb=[right.x+87,right.y+32]
   const boundary=(c,t)=>{const dx=t[0]-c[0],dy=t[1]-c[1],r=Math.max(Math.abs(dx)/87,Math.abs(dy)/32)||1;return [c[0]+dx/r,c[1]+dy/r]}
   const points=a===b?[[left.x+174,ca[1]],[left.x+199,ca[1]],[left.x+199,left.y-20],[ca[0],left.y-20],[ca[0],left.y]]:[boundary(ca,cb),boundary(cb,ca)]
   links.push(edge(await stableId('e',[a,b,String(n)]),a,b,e.text,points,{arrow:!['--','*--','o--'].includes(e.op),dashed:e.op==='..>'}))
 }
 return {version:1,id,blocks,links}
}
async function timing(lines,id){
 const states=[],samples=[]
 for(const [line,value] of lines){
   const parts=value.match(/^(\S+)\s*:\s*(.+)$/),time=parts&&Number(parts[1])
   if(!parts||!Number.isFinite(time)||time<0||time>1e12||time<=(samples.at(-1)?.time??-1)||samples.length>=60)
     fail(line,'Укажите возрастающее время в миллисекундах и состояние.')
   const name=clean(parts[2])
   if(!name||Array.from(name).length>500)fail(line,'Неверная подпись состояния.')
   let state=states.findIndex(v=>v.name===name)
   if(state<0){state=states.length;states.push({name,time})}
   samples.push({time,state})
 }
 if(!samples.length)fail(1,'Добавьте хотя бы одну отметку времени.')
 const x0=170,plot=860,right=x0+plot,at=t=>x0+t/Math.max(1,samples.at(-1).time)/1.12*plot,y=i=>40+i*44
 const axis=y(states.length-1)+35,blocks=[block('timing-axis-label','Время, мс',right-16,axis+54,96,23,'text',{moveable:false})]
 const line=(id,points,arrow=false,dashed=false)=>edge(id,undefined,undefined,'',points,{arrow,dashed})
 const links=[line('timing-x',[[x0,axis],[right+12,axis]],true),line('timing-y',[[x0,axis],[x0,y(0)-20]],true)]
 for(let i=0;i<states.length;i++){
   const key=await stableId('s',[String(states[i].time)])
   blocks.push(block(key,states[i].name,12,y(i)-11,x0-22,23,'text',{moveable:false}))
   links.push(line(key+'-grid',[[x0+1,y(i)],[right,y(i)]],false,true))
 }
 const steps=[],rows=[-Infinity,-Infinity,-Infinity]
 for(let i=0;i<samples.length;i++){
   const {time,state}=samples[i],x=at(time),key=await stableId('t',[String(time)]),w=Math.max(String(time).length*7+10,26)
   if(i)steps.push([x,y(samples[i-1].state)])
   steps.push([x,y(state)])
   links.push(line(key+'-tick',[[x,axis-4],[x,axis+5]]))
   const row=rows.findIndex(end=>x-w/2>end+4)
   if(row>=0){blocks.push(block(key,String(time),x-w/2,axis+6+row*18,w,23,'text',{moveable:false}));rows[row]=x+w/2}
 }
 steps.push([right,y(samples.at(-1).state)]);links.push(line('timing-step',steps))
 return {version:1,id,blocks,links}
}
export async function compileSema(source,id){
 if(encoder.encode(source).length>96000)fail(1,'Описание схемы превышает 96 КБ.')
 const lines=source.replace(/^\uFEFF/,'').split(/\r?\n/).map((text,i)=>[i+1,text.trim()]).filter(([,t])=>t&&!t.startsWith('%%')&&!t.startsWith('//'))
 const [line,header]=lines.shift()??[1,'']
 const [kind,orientation,...extras]=header.split(/\s+/),name=kind.toLowerCase().replace(/[-_]/g,'')
 if(['sequence','sequencediagram'].includes(name)){
   if(orientation)fail(line,'После заголовка последовательности нет дополнительных полей.')
   return sequence(lines,id)
 }
 if(['timing','timingdiagram'].includes(name)){
   if(orientation)fail(line,'Отметки временной диаграммы указываются с новой строки.')
   return timing(lines,id)
 }
 if(!['flowchart','graph','class','classdiagram','state','statediagram','statediagramv2','usecase','usecasediagram','activity','activitydiagram','interactionoverview','interactionoverviewdiagram','object','objectdiagram','component','componentdiagram','compositestructure','compositestructurediagram','package','packagediagram','deployment','deploymentdiagram','profile','profilediagram','communication','communicationdiagram'].includes(name))
   fail(line,'Этот тип короткого описания пока не поддерживается в веб-редакторе.')
 if(extras.length||orientation&&!['LR','RL','TD','TB','BT'].includes(orientation))fail(line,'Ожидалось направление LR, RL, TD, TB или BT.')
 return graph(lines,id,name,orientation??(name.startsWith('state')||name.startsWith('activity')?'TD':'LR'))
}
