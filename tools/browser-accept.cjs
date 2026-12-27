// Development-only acceptance sweep: all four colors in light/dark, viewports 360-1440 px, axe A/AA,
// fixed area bar below 760 px that never covers the focused control.
// Usage like browser-check.cjs (synthetic fixture manifest). Logs in once (session limit).
const fs=require('fs');const {chromium}=require('playwright');
const axe=require('axe-core');
(async()=>{
const fx=JSON.parse(fs.readFileSync(process.argv[2],'utf8'));
const b=await chromium.launch({headless:true});
const pal=['kobalt','tanne','pflaume','graphit'];
const paths=['/admin/overview','/admin/sources','/admin/sources/detail?id=alpha','/admin/plans','/admin/jobs','/admin/storage','/admin/storage/pool','/admin/targets','/admin/sources/new','/admin/energy','/admin/vault','/admin/system','/admin/agents/connect','/admin/system/network','/admin/system/services','/admin/system/power','/admin/system/certificates','/admin/system/updates','/admin/system/config','/admin/system/diagnostics','/admin/system/notify','/admin/setup/firewall','/admin/identities'];
const vps=[[1440,1000],[1024,768],[768,1024],[760,900],[759,900],[640,500],[390,844],[360,800]];
const problems=[];let n=0;const shots=process.argv[3];if(shots)fs.mkdirSync(shots,{recursive:true,mode:0o700});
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

// Same session in separate contexts: theme/color cookies stay independent.
const state=await ctx.storageState();
const sweep=async(theme,colors)=>{
 const ctx=await b.newContext({clientCertificates:[{origin:fx.url,certPath:pair[0],keyPath:pair[1]}],storageState:state,locale:'de-DE',reducedMotion:'reduce'});
 const page=await ctx.newPage();
 for(const p of colors){
 await ctx.addCookies([{name:'__Host-urbackupos-theme',value:theme,url:fx.url,secure:true},{name:'__Host-urbackupos-palette',value:p,url:fx.url,secure:true}]);
 for(const path of paths){
  const vlist=(p==='kobalt')?vps:[vps[0],vps[7]];
  for(const [w,h] of vlist){
   await page.setViewportSize({width:w,height:h});
   const r=await page.goto(fx.url+path);
   if(r.status()>=400){problems.push(`${theme}/${p}${path} status ${r.status()}`);continue;}
   n++;
   const ov=await page.evaluate(()=>document.documentElement.scrollWidth>document.documentElement.clientWidth+1);
   if(ov)problems.push(`${theme}/${p}${path} @${w}: horizontal overflow`);
   const fixed=await page.evaluate(()=>getComputedStyle(document.querySelector('.areas')).position==='fixed');
   if(fixed!==(w<760))problems.push(`${path} @${w}: area bar fixed=${fixed}`);
   if(p==='kobalt'&&w===360){
    const hidden=await page.evaluate(()=>{const bar=document.querySelector('.areas').getBoundingClientRect().top;const bad=[];
     for(const el of document.querySelectorAll('main a[href],main button:not([disabled]),main input:not([type=hidden]),main select,main textarea,.stage .bar button,.pages a')){
      el.focus();if(document.activeElement!==el)continue;const r=el.getBoundingClientRect();
      if(r.height<bar&&r.bottom>bar+1)bad.push(el.outerHTML.slice(0,80));}
     return bad;});
    for(const el of hidden)problems.push(`${theme}${path} @${w}: focus covered ${el}`);
    await page.evaluate(()=>{document.activeElement.blur();scrollTo(0,0);});
   }
   await page.evaluate(axe.source);
   const res=await page.evaluate(async()=>window.axe.run(document,{runOnly:{type:'tag',values:['wcag2a','wcag2aa','wcag21a','wcag21aa','wcag22aa']}}));
   if(shots)await page.screenshot({path:`${shots}/${theme}-${p}-${w}-${path.replace(/[^a-z]+/g,'_')}.png`,fullPage:w>760});
   for(const v of res.violations)problems.push(`${theme}/${p}${path} @${w}: axe ${v.id} x${v.nodes.length} ${v.nodes[0].target}`);
  }}
}
 await ctx.close();
};
await Promise.all(['light','dark'].flatMap(theme=>[sweep(theme,pal.slice(0,1)),sweep(theme,pal.slice(1))]));
console.log('pages checked',n);console.log(problems.length?problems.join('\n'):'NO PROBLEMS');if(problems.length)process.exitCode=1;
await b.close();})();
