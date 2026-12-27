// Изолированные процессы и ответы, только внутри тестового Docker без внешней сети.
const fs=require('node:fs'), http=require('node:http'), cp=require('node:child_process'), path=require('node:path')
const [name,station]=process.argv.slice(2)
const codex=name==='codex'
const bin=codex?'/native/codex/vendor/aarch64-unknown-linux-musl/bin/codex':'/native/claude/claude'
const home=process.cwd()
const log=(...args)=>console.error(name,...args)
let turn=0, hooked=false, id=0, rev=0, seq=0, active=false
const server=http.createServer((req,res)=>{
 let raw=''
 req.on('data',s=>raw+=s)
 req.on('end',()=>{
  if (!/\/(responses|messages)(\?|$)/.test(req.url)) {res.writeHead(404);res.end('{}');return}
  const body=JSON.parse(raw)
  const tools=body.tools||[]
  const last=(body.messages||body.input).at(-1)
  const text=JSON.stringify(last)
  const clean=text.replace(/\\/g,"")
  if(/"id":\s*\d+/.test(clean)&&/"revision":\s*\d+/.test(clean)){
   id=+clean.match(/"id":\s*(\d+)/)[1]
   rev=+clean.match(/"revision":\s*(\d+)/)[1]
  }
  const ns=tools.find(t=>t.type==='namespace'&&t.name.includes('sema'))
  const task=(ns?.tools||tools).find(t=>t.name?.endsWith('executor_task'))
  if(codex&&active&&turn===0)log('tools',tools.filter(t=>t.name?.includes('sema')).map(t=>[t.type,t.name,t.tools?.map(f=>f.name)]))
  const sequence=['create','claim','pass',null,'status','claim','pass',null]
  if(turn===4&&raw.includes('Сёма ждёт следующий шаг'))hooked=true
  const op=active?sequence[turn++]:null
  log(active?turn:'автономно',op,id,rev,task?.name||'нет инструмента')
  if(op&&(!task||op!=='create'&&!id)){
   log('не подтверждён вызов',clean.slice(-310),tools.filter(t=>t.name?.includes('sema')).length)
   res.writeHead(400);res.end('{}');return
  }
  const args=op==='create'?{operation:op,goal:'console-'+name,checks:['Макет','Телефон'],request:'interactive-'+name}:
    op==='status'?{operation:op,id}:{operation:op,id,revision:rev,...(op==='pass'?{result:'Готово',evidence:'Экран '+turn}:{})}
  const msg='Готово'
  const uid=String(++seq)
  res.writeHead(200,{'content-type':'text/event-stream','cache-control':'no-cache'})
  const send=(type,obj)=>res.write('event: '+type+'\n'+'data: '+JSON.stringify({type,...obj})+'\n\n')
  if(!codex){
   const usage={input_tokens:15,output_tokens:1}
   send('message_start',{message:{id:'msg_test'+uid,type:'message',role:'assistant',content:[],model:'claude-sonnet-4-5',stop_reason:null,stop_sequence:null,usage}})
   send('content_block_start',{index:0,content_block:op?{type:'tool_use',id:'toolu_'+uid,name:task.name,input:{}}:{type:'text',text:''}})
   send('content_block_delta',{index:0,delta:op?{type:'input_json_delta',partial_json:JSON.stringify(args)}:{type:'text_delta',text:msg}})
   send('content_block_stop',{index:0})
   send('message_delta',{delta:{stop_reason:op?'tool_use':'end_turn',stop_sequence:null},usage})
   send('message_stop',{})
  }else{
   const item=op?{type:'function_call',namespace:ns?.name,name:task.name,id:'fc_'+uid,call_id:'call_'+uid,arguments:JSON.stringify(args),status:'completed'}:
    {id:'msg_'+uid,type:'message',role:'assistant',status:'completed',content:[{type:'output_text',text:msg,annotations:[]}]}
   const response={id:'resp_'+uid,object:'response',model:'gpt-5.4',status:'completed',output:[item]}
   send('response.created',{response:{...response,status:'in_progress',output:[]}})
   send('response.output_item.added',{output_index:0,item:op?{...item,status:'in_progress',arguments:''}:{...item,status:'in_progress',content:[]}})
   if(op)send('response.function_call_arguments.delta',{item_id:item.id,output_index:0,delta:item.arguments})
   else send('response.output_text.delta',{item_id:item.id,output_index:0,content_index:0,delta:msg})
   send('response.output_item.done',{output_index:0,item})
   send('response.completed',{response})
  }
  res.end()
 })
})
server.listen(0,'127.0.0.1',async()=>{
 const api='http://127.0.0.1:'+server.address().port
 const env={PATH:'/usr/local/bin:/usr/bin:/bin',HOME:home,OPENAI_API_KEY:'fixture',CODEX_API_KEY:'fixture',ANTHROPIC_API_KEY:'fixture',ANTHROPIC_BASE_URL:api,CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC:'1'}
 cp.execFileSync('git',['init','-q'],{env})
 const invoke=(args)=>new Promise((resolve,reject)=>{
  const child=cp.spawn(bin,args,{env,timeout:38000})
  let out='',err=''
  child.stdout.on('data',d=>out+=d)
  child.stderr.on('data',d=>err+=d)
  child.stdin.end('Проверьте только тестовое поручение.\n')
  child.on('exit',code=>{
   if(code!==0||active&&(!hooked||turn!==8)){
    log('завершение',code,err.slice(-480),out.slice(-520))
    reject(new Error('не подтверждено автоматическое продолжение'))
   }else resolve(out)
  })
 })
 try {
  const base=codex?['exec','-c','model_provider="fixture"','-c','model_providers.fixture={ name = "Fixture", base_url = "'+api+'/v1", wire_api = "responses" }','--json','--sandbox','read-only','--model','gpt-5.4']:
   ['--print','--output-format','json','--tools','','--model','claude-sonnet-4-5','--strict-mcp-config','--setting-sources','']
  const first=await invoke(codex?[...base,'-']:base)
  const session=codex?JSON.parse(first.split('\n')[0]).thread_id:JSON.parse(first).session_id
  if(!session||seq!==1)throw Error('автономный ход')
  active=true
  env.SEMA_EXECUTOR_SESSION_ID=session
  env.TEST_STATION_HOME=station
  env.TEST_CLIENT=codex?'Codex':'Claude Code'
  const mcp={command:'/semaagent',args:['-home',station],env:{SEMA_EXECUTOR_SESSION_ID:session}}
  const settings={hooks:{Stop:[{hooks:[{type:'command',command:'/usr/local/bin/node /fixture-hook.cjs'}]}]}}
  const call=codex?[...base,'-c','mcp_servers.sema={command="/semaagent",args=["-home","'+station+'"],env={SEMA_EXECUTOR_SESSION_ID="'+session+'"}, enabled_tools=["executor_task"],tools={executor_task={approval_mode="approve"}}}','resume',session,'-']:
   [...base,'--resume',session,'--mcp-config',JSON.stringify({mcpServers:{sema:mcp}}),'--allowedTools','mcp__sema__executor_task','--settings',JSON.stringify(settings)]
  await invoke(call)
  log('продолжение',hooked,fs.readFileSync('stop.log','utf8'))
 } catch(e){log(e.message,fs.existsSync('stop.log')?fs.readFileSync('stop.log','utf8'):'нет события');process.exitCode=1}
 finally{server.close()}
})
