// Development-only acceptance sweep: all palettes in light/dark, viewports 360-1440 px, axe A/AA.
// Usage like browser-check.cjs (synthetic fixture manifest). Logs in once (session limit).
const fs=require('fs');const {chromium}=require('playwright');
const axe=require('axe-core');
(async()=>{
const fx=JSON.parse(fs.readFileSync(process.argv[2],'utf8'));
const b=await chromium.launch({headless:true});
const pal=['slate','github','vscode','solarized','nord','dracula','one','gruvbox','catppuccin','tokyo'];
const paths=['/admin/overview','/admin/sources','/admin/sources/detail?id=alpha','/admin/plans','/admin/jobs','/admin/storage','/admin/system','/admin/agents/connect','/admin/setup/firewall','/admin/identities'];
const vps=[[1440,1000],[390,844],[360,800],[640,500]];
const problems=[];let n=0;
const pair=fx.certificates.admin;
 const ctx=await b.newContext({clientCertificates:[{origin:fx.url,certPath:pair[0],keyPath:pair[1]}],viewport:{width:1440,height:1000},locale:'de-DE',reducedMotion:'reduce'});
 const page=await ctx.newPage();
 await page.goto(fx.url+'/admin/login');
 await page.getByRole('heading',{name:'Verwaltung öffnen',exact:true}).waitFor();
 await page.getByRole('button',{name:'Verwaltung öffnen'}).focus();
 const loginReply=page.waitForResponse(res=>res.request().method()==='POST'&&new URL(res.url()).pathname==='/admin/login');
 await page.keyboard.press('Enter');
 const lg=await loginReply; if(lg.status()!==303){console.log('login',lg.status(),JSON.stringify(lg.request().headers()));}
 await page.waitForURL('**/admin/overview');

for(const theme of ['light','dark']){for(const p of pal){
 await ctx.addCookies([{name:'__Host-urbackupos-theme',value:theme,url:fx.url,secure:true},{name:'__Host-urbackupos-palette',value:p,url:fx.url,secure:true}]);
 for(const path of paths){
  const vlist=(p==='slate')?vps:[vps[0],vps[2]];
  for(const [w,h] of vlist){
   await page.setViewportSize({width:w,height:h});
   const r=await page.goto(fx.url+path);
   if(r.status()>=400){problems.push(`${theme}/${p}${path} status ${r.status()}`);continue;}
   n++;
   const ov=await page.evaluate(()=>document.documentElement.scrollWidth>window.innerWidth+1);
   if(ov)problems.push(`${theme}/${p}${path} @${w}: horizontal overflow`);
   await page.evaluate(axe.source);
   const res=await page.evaluate(async()=>window.axe.run(document,{runOnly:{type:'tag',values:['wcag2a','wcag2aa','wcag21a','wcag21aa','wcag22aa']}}));
   for(const v of res.violations)problems.push(`${theme}/${p}${path} @${w}: axe ${v.id} x${v.nodes.length} ${v.nodes[0].target}`);
  }}
}}
console.log('pages checked',n);console.log(problems.length?problems.join('\n'):'NO PROBLEMS');
await b.close();})();
