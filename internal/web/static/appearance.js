(()=>{
const pixelSkies = new Map();
function pixelSky(night) {
  if (pixelSkies.has(night)) return pixelSkies.get(night);
  const c = document.createElement("canvas");
  c.width = 640;
  c.height = 72;
  const ctx = c.getContext("2d");
  let seed = 1201;
  const rand = n => Math.floor(((seed = seed * 16807 % 2147483647) / 2147483647) * n);
  function rect(color,x,y,w=1,h=1) {
    ctx.fillStyle = color;
    ctx.fillRect(x,y,w,h);
  }
  function disk(color,x,y,r) {
    for (let dy = -r; dy <= r; dy++) {
      const dx = Math.round(Math.sqrt(r*r - dy*dy));
      rect(color,x-dx,y+dy,dx*2+1);
    }
  }
  const sky = night ? ["#11132e","#171a43","#212456","#292f68","#303d7f","#3c5094","#5266a9","#6189b6","#83bccc"]
    : ["#232049","#2b265d","#383174","#504492","#7255a4","#a766ad","#e685a5","#ffab91","#ffce90"];
  const [ink,shade,ridge,peak,lit] = night
    ? ["#0b1027","#191e43","#2e386a","#475487","#a9dfe4"]
    : ["#171538","#30275e","#564384","#9b5b95","#ffe58a"];
  const bands = [0,14,24,31,35,39,43,47,51];
  bands.forEach((y,i) => {
    rect(sky[i],0,y,c.width,c.height-y);
    if (i) for(let j=0;j<65;j++) rect(sky[i-1],rand(c.width),y,1+rand(9));
  });
  for (let i=0;i<176;i++) {
    const x=rand(c.width),y=rand(39);
    rect(y < 29 ? "#c0c6ff3d" : i%4 ? "#bbbaff85" : "#ffefbc",x,y);
    if (y >= 30 && i%4===0) {
      rect("#fff4d4",x-1,y,3);
      rect("#fff4d4",x,y-1,1,3);
    }
  }
  const sunX=300;
  if (night) {
    disk("#ffeec1",sunX,39,7);
    disk(sky[4],sunX+3,37,6);
  } else {
    disk("#ffca86",sunX,47,12);
    disk("#fff3b1",sunX,47,10);
  }
  for (let i=0;i<38;i++) {
    const x=rand(c.width),y=38+rand(14);
    if (x > sunX-32 && x < sunX+9 && y<47) continue;
    const color=night?"#7077ba":"#ffb285";
    rect(color,x,y,5+rand(22));
    rect(color,x+4,y-1,2+rand(6));
  }
  // Three stepped ridgelines recede into the valley.
  for(let x=0;x<c.width;x++) {
    const edge=Math.min(1,Math.abs(x-sunX)/72);
    const y=54-Math.floor(edge*(9+5*Math.sin(x*.093)+2*Math.cos(x*.21))+rand(2));
    rect(peak,x,y,1,59-y);
    const z=56-Math.floor(edge*(6+5*Math.cos(x*.057)+3*Math.sin(x*.14))+rand(2));
    rect(ridge,x,z,1,59-z);
    const front=58-Math.floor(edge*(5+4*Math.sin(x*.08))+rand(2));
    rect(shade,x,front,1,60-front);
  }
  rect(night?"#344780":"#966198",0,59,640,13);
  for(let i=0;i<440;i++) {
    const x=rand(c.width),y=59+rand(13);
    rect(i%2?ridge:peak,x,y,rand(10)+1);
  }
  for(let y=59;y<72;y++) {
    const span=5+rand(10);
    rect(y%3 ? sky[7] : lit,sunX-span+rand(5),y,span*2-rand(6));
    rect(lit,sunX+rand(13)-8,y,rand(5)+1);
  }
  function pine(x,y,h,color) {
    rect(color,x,y-h,1,h);
    for(let i=2;i<h-1;i++){
      const radius=Math.floor(i*.17 + i%5*.43);
      if(radius>0) rect(color,x-radius,y-h+i,2*radius+1);
    }
  }
  for(let x=0;x<640;x++) {
    const offset=Math.abs(x-sunX);
    if(offset<31) continue;
    const y=65-Math.floor(Math.min(1,(offset-31)/55)*(7+4*Math.cos(x*.09)))+rand(2);
    rect(ink,x,y,1,72-y);
    if(rand(7)===1) pine(x,y+1,4+rand(offset<53?6:20),ink);
  }
  // Lit observatory with a split dome and a telescope above the tree line.
  const tower=354;
  for(let x=-28;x<=32;x++) {
    const y=54+Math.floor(x*x/68)+rand(2);
    rect(ink,tower+x,y,1,72-y);
  }
  rect(ink,tower-12,48,24,9);
  rect(shade,tower-11,49,10,6);
  disk(ink,tower,45,9);
  disk(ridge,tower-1,45,7);
  disk(shade,tower+1,46,7);
  for(let i=0;i<10;i++) rect(ink,tower-13+i,34+i,4,4);
  rect(lit,tower-12,35,2);
  rect(ink,tower-11,44,22,5);
  rect(peak,tower-10,45,19);
  for(let i=0;i<4;i++) rect("#ffcf72",tower-8+i*5,50,2,2);
  pine(tower+14,56,17,ink);
  pine(tower+19,57,12,ink);
  const image = "url(" + c.toDataURL() + ")";
  pixelSkies.set(night,image);
  return image;
}

const root = document.documentElement;
const os = matchMedia('(prefers-color-scheme: dark)');
const next = {System:'Light', Light:'Dark', Dark:'System'};
function apply() {
  const {style, color} = root.dataset;
  const dark = color === 'Dark' || (color === 'System' && os.matches);
  root.dataset.theme = dark ? 'dark' : 'light';
  root.toggleAttribute('data-pixel', style === 'Pixel M0');
  if (style === 'Pixel M0' || document.querySelector('.specimens')) root.style.setProperty('--pixel-sky',pixelSky(dark));
  const cycle = document.querySelector('.theme-switch');
  if (cycle) {
    cycle.value = next[color]; cycle.replaceChildren(window.zibaUI.icon(color));
    const mode = color==='System' ? 'System (' + root.dataset.theme + ')' : color.toLowerCase();
    cycle.title = 'Appearance: ' + mode + '. Switch to ' + next[color].toLowerCase();
    cycle.setAttribute('aria-label',cycle.title);
  }
  for (const button of document.querySelectorAll('[data-reading-style]')) {
    button.setAttribute('aria-pressed',String(button.value===style));
  }
  for (const field of document.querySelectorAll('.preference-options input')) {
    field.checked = field.value === (field.name === 'theme' ? color : style);
  }
  for (const summary of document.querySelectorAll('[data-setting-value=appearance]')) {
    summary.textContent = style + ' · ' + color;
  }
  window.dispatchEvent(new Event('appearance'));
}
apply();
document.addEventListener('DOMContentLoaded', () => {
  if (!window.zibaUI) return;
  // A native choice still awaits Apply. Do not reset it or persist it
  // implicitly when the remaining scripts arrive.
  if ([...document.querySelectorAll('.preference-options input')].some(window.zibaUI.edited)) return;
  apply();
  os.addEventListener('change',apply);
  document.addEventListener('submit',event => {
    if (!event.target.matches('form[action="/appearance"]') || !event.submitter?.name) return;
    event.preventDefault();
    choose(event.submitter);
    if (event.submitter.matches('.theme-switch')) {
      const mode = root.dataset.color;
      window.zibaUI.toast(mode==='System'?'System theme · '+root.dataset.theme:mode+' theme');
    }
  });
  document.addEventListener('change',event => {
    if (event.target.matches('.preference-options input:checked')) choose(event.target);
  });
  const submit = document.querySelector('#apply-appearance > button');
  if (submit) submit.hidden = true;
});
function choose({name,value}) {
  window.zibaChoices?.dismiss();
  const anchor = [...document.querySelectorAll('[data-article],.entries li')].find(row => row.getBoundingClientRect().bottom > 40);
  const top = anchor?.getBoundingClientRect().top;
  root.dataset[name === 'style' ? 'style' : 'color'] = value;
  try { document.cookie = name + '=' + value + '; Path=/; Max-Age=31536000; SameSite=Lax'; } catch {}
  apply();
  if (anchor && scrollY > 0) requestAnimationFrame(() => scrollBy(0,anchor.getBoundingClientRect().top - top));
}
})();
