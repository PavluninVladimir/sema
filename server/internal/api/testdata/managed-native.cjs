#!/usr/local/bin/node
// Тестовый транспорт. В Docker доступны только loopback и тестовые каталоги.
const fs=require('node:fs'), http=require('node:http'), cp=require('node:child_process')
const input=fs.readFileSync(0,'utf8')
const {client,resume}=JSON.parse(input.trim().split('\n').at(-1))
const [name,bin]=({
 'Claude Code':['claude','/native/claude/claude'],
 'Qwen Code':['qwen','/native/qwen/cli.js'],
 'Codex':['codex','/native/codex/vendor/aarch64-unknown-linux-musl/bin/codex']
})[client]
const log=line=>fs.appendFileSync('native-'+name+'.log',line+'\n')
const mock=http.createServer((req,res)=>{
 let body=''
 req.on('data',s=>body+=s)
 req.on('end',()=>{
  if (!/\/(responses|chat\/completions|messages)(\?|$)/.test(req.url)) {res.writeHead(404);res.end('{}');return}
  const history=body.includes('offline-anchor')
  log([resume,history].join(' '))
  const text=JSON.stringify({outcome:'pass',result:'Проверено',evidence:history?'контекст сохранён':'offline-anchor'})
  res.writeHead(200,{'content-type':'text/event-stream','cache-control':'no-cache'})
  const send=(type,obj)=>res.write((type?'event: '+type+'\n':'')+'data: '+JSON.stringify(type?{type,...obj}:obj)+'\n\n')
  if(name==='claude'){
   const usage={input_tokens:15,output_tokens:1}
   send('message_start',{message:{id:'msg_test',type:'message',role:'assistant',content:[],model:'claude-sonnet-4-5',stop_reason:null,stop_sequence:null,usage}})
   send('content_block_start',{index:0,content_block:{type:'text',text:''}})
   send('content_block_delta',{index:0,delta:{type:'text_delta',text}})
   send('content_block_stop',{index:0})
   send('message_delta',{delta:{stop_reason:'end_turn',stop_sequence:null},usage})
   send('message_stop',{})
  }else if(name==='codex'){
   const item={id:'msg_1',type:'message',role:'assistant',status:'completed',content:[{type:'output_text',text,annotations:[]}]}
   const response={id:'resp_'+Number(resume),object:'response',model:'gpt-5.4',status:'completed',output:[item]}
   send('response.created',{response:{...response,status:'in_progress',output:[]}})
   send('response.output_item.added',{output_index:0,item:{...item,status:'in_progress',content:[]}})
   send('response.output_text.delta',{item_id:item.id,output_index:0,content_index:0,delta:text})
   send('response.output_item.done',{output_index:0,item})
   send('response.completed',{response})
  }else{
   for(const delta of [{role:'assistant',content:text},{}])
    send('',{id:'local',object:'chat.completion.chunk',model:'qwen-test',created:1,choices:[{index:0,delta,finish_reason:delta.content?null:'stop'}]})
   res.write('data: [DONE]\n\n')
  }
  res.end()
 })
})
mock.listen(0,'127.0.0.1',()=>{
 const api='http://127.0.0.1:'+mock.address().port
 const env={...process.env,OPENAI_BASE_URL:api+'/v1',OPENAI_API_KEY:'fixture',CODEX_API_KEY:'fixture',ANTHROPIC_API_KEY:'fixture',ANTHROPIC_BASE_URL:api,CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC:'1'}
 const args=process.argv.slice(2)
 if(name==='codex'){
  cp.execFileSync('git',['init','-q'],{env})
  args.splice(1,0,'-c','model_provider="fixture"','-c','model_providers.fixture={ name = "Fixture", base_url = "'+api+'/v1", wire_api = "responses" }')
 }
 if(name==='qwen'){
  const d=env.HOME+'/.qwen';fs.mkdirSync(d,{recursive:true})
  fs.writeFileSync(d+'/settings.json',JSON.stringify({security:{auth:{selectedType:'openai'}}}))
 }
 const child=cp.spawn(name==='qwen'?process.execPath:bin,name==='qwen'?[bin,...args]:args,{env,stdio:['pipe','inherit',fs.openSync(name+'.err','a')]})
 child.stdin.end(input)
 child.on('exit',code=>{mock.close();process.exitCode=code??1})
})
