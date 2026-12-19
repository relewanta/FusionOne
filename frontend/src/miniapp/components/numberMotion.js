export const motionPreference=matchMedia('(prefers-reduced-motion: reduce)');
export function tween(el,frames,options={}){if(!el||motionPreference.matches||!el.animate)return null;const a=el.animate(frames,{duration:280,easing:'cubic-bezier(.2,.8,.2,1)',...options});a.finished.catch(()=>{});return a;}
export function settle(list){return Promise.allSettled(list.filter(Boolean).map(a=>a.finished));}
// The accessible value changes immediately; only its presentation rolls.
const numericPattern = /-?\d+(?:[\u00a0\u202f ]\d{3})*(?:[.,]\d+)?/g;
const numberEase = 'cubic-bezier(.18,.78,.24,1)';
function partsOf(text) {
  const parts = [], regex = new RegExp(numericPattern.source, 'g');
  let end = 0, match;
  while ((match = regex.exec(text))) {
    parts.push({ type:'unit', text:text.slice(end,match.index) });
    parts.push({ type:'number', text:match[0] });
    end = match.index + match[0].length;
  }
  parts.push({ type:'unit', text:text.slice(end) });
  return parts;
}
function digit(text) {
  const el = document.createElement('span'); el.className='digit-glyph'; el.dataset.glyph=text; return el;
}
function slotWidth(character) { return /\d/.test(character) ? '.62em' : /\s/.test(character) ? '.27em' : '.29em'; }
function finishSlot(slot, character) {
  slot._revision=(slot._revision||0)+1;
  slot.getAnimations({subtree:true}).forEach(a=>a.cancel());
  slot.dataset.character=character; slot._target=character; slot._retiring=false;
  slot.className='number-slot'+(/\d/.test(character)?'':/\s/.test(character)?' space':' punctuation');
  slot.style.width=slotWidth(character); slot.replaceChildren(digit(character));
}
function animateSlot(slot, character, direction, enter=false) {
  if (slot._target === character && !enter && !slot._retiring) return;
  if (motionPreference.matches) { finishSlot(slot,character); return; }
  const retiring=slot._retiring, presentedWidth=slot.getBoundingClientRect().width;
  const visible=[...slot.querySelectorAll('.digit-glyph')].map(el=>{
    const style=getComputedStyle(el);
    return { character:el.dataset.glyph, opacity:Number(style.opacity), y:style.transform==='none'?0:new DOMMatrixReadOnly(style.transform).m42 };
  }).sort((a,b)=>b.opacity-a.opacity)[0];
  slot._revision=(slot._revision||0)+1;const revision=slot._revision;
  slot.getAnimations({subtree:true}).forEach(a=>a.cancel());
  slot._target=character;slot.dataset.character=character;slot._retiring=false;
  slot.className='number-slot'+(/\d/.test(character)?'':/\s/.test(character)?' space':' punctuation');
  const distance=Math.max(12,(parseFloat(getComputedStyle(slot).fontSize)||16)*1.15);
  const old=visible && !enter ? digit(visible.character) : null, next=digit(character);
  slot.replaceChildren(...(old?[old,next]:[next]));
  slot.style.width=slotWidth(character);
  const animations=[];
  if (old && visible.character===character) {
    old.remove();
    animations.push(tween(next,[{opacity:visible.opacity,transform:'translateY('+visible.y+'px)'},{opacity:1,transform:'translateY(0)'}],{duration:240,easing:numberEase}));
  } else {
    // Keep the outgoing glyph hidden until the longer incoming animation settles.
    if(old) animations.push(tween(old,[{opacity:visible.opacity,transform:'translateY('+visible.y+'px)'},{opacity:0,transform:'translateY('+(-direction*distance)+'px)'}],{duration:250,easing:numberEase,fill:'forwards'}));
    animations.push(tween(next,[{opacity:0,transform:'translateY('+(direction*distance)+'px)'},{opacity:1,transform:'translateY(0)'}],{duration:340,easing:numberEase}));
  }
  if(enter||retiring)animations.push(tween(slot,[{width:enter?'0px':presentedWidth+'px',opacity:retiring?0.7:1},{width:slotWidth(character),opacity:1}],{duration:280,easing:numberEase}));
  settle(animations).then(()=>{if(slot._revision===revision){slot.replaceChildren(digit(character));slot.style.width=slotWidth(character);animations.forEach(a=>a?.cancel());}});
}
function updateGroup(group, text, animate) {
  const previous=group.dataset.value||'', direction=parseFloat(text.replace(/\s/g,'').replace(',','.'))>=parseFloat(previous.replace(/\s/g,'').replace(',','.'))?1:-1;
  const slots=new Map([...group.children].filter(el=>el.classList.contains('number-slot')).map(el=>[Number(el.dataset.place),el]));
  const characters=[...text], used=new Set(), ordered=[], updates=[];
  characters.forEach((character,index)=>{
    const place=characters.length-index-1;
    let cell=slots.get(place);const fresh=!cell;
    if(!cell){cell=document.createElement('span');cell.className='number-slot';cell.dataset.place=place;}
    used.add(place);ordered.push(cell);updates.push({cell,character,fresh});
  });
  const removed=[...slots.entries()].filter(([place])=>!used.has(place)).map(([,cell])=>cell);
  const moving=animate&&!motionPreference.matches;
  group.replaceChildren(...(moving?removed:[]),...ordered);
  updates.forEach(({cell,character,fresh})=>{
    if(!moving)finishSlot(cell,character);
    else animateSlot(cell,character,direction,fresh);
  });
  if(moving){
    removed.forEach(cell=>{
      cell._revision=(cell._revision||0)+1;const revision=cell._revision;
      const style=getComputedStyle(cell),width=cell.getBoundingClientRect().width+'px';
      cell.getAnimations({subtree:true}).forEach(a=>a.cancel());cell._retiring=true;
      const animation=tween(cell,[{width,opacity:Number(style.opacity)},{width:'0px',opacity:0}],{duration:220,easing:numberEase});
      settle([animation]).then(()=>{if(cell._revision===revision)cell.remove();});
    });
  } else removed.forEach(cell=>cell.getAnimations({subtree:true}).forEach(a=>a.cancel()));
  group.dataset.value=text;
}
export function createNumber(text) {
  const el=document.createElement('span');el.className='number-motion';
  const reader=document.createElement('span');reader.className='number-reader';
  const visual=document.createElement('span');visual.className='number-visual';visual.setAttribute('aria-hidden','true');
  el.append(reader,visual);updateNumber(el,text,false);return el;
}
export function updateNumber(el,text,animate=true) {
  if(el.dataset.numberValue===text && animate)return;
  const visual=el.querySelector('.number-visual'), reader=el.querySelector('.number-reader');
  const previous=new Map([...visual.children].map(child=>[child.dataset.part,child]));
  const next=[];
  partsOf(text).forEach((part,index)=>{
    const key=part.type+':'+index;let item=previous.get(key);
    if(!item){item=document.createElement('span');item.dataset.part=key;item.className=part.type==='number'?'number-group':'number-unit';}
    if(part.type==='number')updateGroup(item,part.text,animate&&Boolean(el.dataset.numberValue));
    else{const changed=item.dataset.text!==undefined&&item.dataset.text!==part.text;item.dataset.text=part.text;if(changed&&animate)tween(item,[{opacity:.45},{opacity:1}],{duration:180});}
    next.push(item);
  });
  visual.replaceChildren(...next);
  reader.textContent=text;el.dataset.numberValue=text;
}
