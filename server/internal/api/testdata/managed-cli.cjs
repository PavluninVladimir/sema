#!/usr/local/bin/node
// Synthetic clients for the isolated station test. No network or provider credentials.
const fs = require("node:fs"), {randomUUID} = require("node:crypto");
const args=process.argv.slice(2);
const input=JSON.parse(fs.readFileSync(0,"utf8").trim().split("\n").at(-1));
const {client,goal,check,resume,thread,model}=input;
if (!/^[a-z0-9-]+$/.test(goal)) throw Error("fixture goal");
const state=goal+".jsonl";
const history=fs.existsSync(state)?fs.readFileSync(state,"utf8").trim().split("\n").map(x=>JSON.parse(x)):[];
const id=thread || randomUUID();
if (history.length && (!resume || history[0].id!==id || history[0].client!==client)) throw Error("changed client or session");
if (resume && !args.includes(id) && args.length) throw Error("missing resume argument");
if (args.length && (!args.includes(model) || args.includes("--last"))) throw Error("unbound routing");
if (goal==="stop" && !history.length) {
 fs.appendFileSync(state,JSON.stringify({id,client,check})+"\n");
 setTimeout(()=>fs.writeFileSync("late","1"),5500);
} else {
 fs.appendFileSync(state,JSON.stringify({id,client,check})+"\n");
 let outcome=goal==="ask" && !check.includes("Проверить локально")?"ask":goal==="limit"?"fail":check==="320 px"?"fail":"pass";
 const report={outcome,result:outcome==="fail"?"Поле обрезано":"Проверка",evidence:"Снимок шириной 320 px"};
 const result=JSON.stringify(report);
 const say=obj=>console.log(JSON.stringify(obj));
 if(client==="Pi") say(report);
 else if(client==="Codex"){
  say({type:"thread.started",thread_id:id});
  say({type:"item.completed",item:{type:"agent_message",text:result}});
  say({type:"turn.completed"});
 }else if(client==="Qwen Code" || client==="Claude Code"){
  const msg={type:"result",subtype:"success",is_error:false,session_id:id,result};
  say(client==="Qwen Code"?[msg]:msg);
 }else say({thread:id,report});
}
