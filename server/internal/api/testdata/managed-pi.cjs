#!/usr/local/bin/node
// Launch the installed Pi in an isolated HOME. Only a loopback model is reachable.
const fs = require("node:fs"), http=require("node:http"), cp=require("node:child_process");
const home=process.env.HOME+"/.pi/agent";
const fake=http.createServer((req,res)=>{
 let body="";
 req.on("data",x=>body+=x);
 req.on("end",()=>{
  const messages=JSON.parse(body).messages;
  const n=messages.filter(x=>x.role==="user").length;
  fs.appendFileSync("real-pi.log",String(n)+"\n");
  const content=JSON.stringify({outcome:"pass",result:"Проверено",evidence:"ход "+n});
  res.writeHead(200,{"content-type":"text/event-stream"});
  for(const delta of [{role:"assistant",content},{}]){
   res.write("data: "+JSON.stringify({id:"local",object:"chat.completion.chunk",model:"offline",created:1,choices:[{index:0,delta,finish_reason:delta.content?null:"stop"}]})+"\n\n");
  }
  res.end("data: [DONE]\n\n");
 });
});
fake.listen(0,"127.0.0.1",()=>{
 fs.mkdirSync(home,{recursive:true});
 fs.writeFileSync(home+"/models.json",JSON.stringify({providers:{fixture:{api:"openai-completions",baseUrl:"http://127.0.0.1:"+fake.address().port+"/v1",apiKey:"fixture-only",models:[{id:"offline",name:"Offline",contextWindow:32000,maxTokens:4000}]}}}));
 const cli=cp.spawn(process.execPath,["/pi/dist/cli.js",...process.argv.slice(2)],{stdio:["inherit","inherit",fs.openSync("real-pi.err","a")]});
 cli.on("exit",code=>{fake.close();process.exitCode=code??1});
});
