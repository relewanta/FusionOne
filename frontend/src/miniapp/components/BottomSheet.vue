<template>
 <Teleport to="body">
  <dialog ref="panel" class="liquid-sheet" :class="{ 'sheet-contained': contained }" :aria-label="title" @cancel.prevent="requestClose" @click="backdrop">
   <div class="sheet-inner">
    <div class="sheet-handle" aria-hidden="true"></div>
    <header class="sheet-heading"><div><h2><slot name="title">{{ title }}</slot></h2><p v-if="subtitle">{{ subtitle }}</p></div><button type="button" :disabled="!dismissible" class="sheet-close" aria-label="Закрыть" @click="requestClose"><AppIcon name="x" :size="18" /></button></header>
    <div ref="body" class="sheet-content" @focusin="keepFocusedControlVisible"><slot /></div>
   </div>
  </dialog>
 </Teleport>
</template>
<script setup>
import { ref, watch, nextTick, onBeforeUnmount } from 'vue'
import AppIcon from './AppIcon.vue'
import { lockBodyScroll } from '@/shared/lib/bodyScrollLock'
import { tween, settle, motionPreference } from './numberMotion'
const props=defineProps({modelValue:Boolean,contained:Boolean,dismissible:{type:Boolean,default:true},title:{type:String,default:''},subtitle:{type:String,default:''}})
const emit=defineEmits(['update:modelValue','closed'])
const panel=ref(null),body=ref(null)
let cycle=0,returnFocus=null,releaseScroll=null
const tg=()=>window.Telegram?.WebApp
let viewportFrame=0
function syncViewport(){
 cancelAnimationFrame(viewportFrame)
 viewportFrame=requestAnimationFrame(()=>{
  const heights=[window.visualViewport?.height, tg()?.viewportHeight, window.innerHeight]
   .map(Number).filter(value=>Number.isFinite(value)&&value>0)
  if(heights.length){
   const height=Math.min(...heights)
   const offset=Number(window.visualViewport?.offsetTop)||0
   document.documentElement.style.setProperty('--fusion-viewport-height',`${height}px`)
   document.documentElement.style.setProperty('--fusion-viewport-bottom',`${Math.max(0,window.innerHeight-offset-height)}px`)
  }
 })
}
function keepFocusedControlVisible(event){
 const target=event.target
 if(!(target instanceof HTMLElement)||!target.matches('input,select,textarea,[contenteditable="true"]'))return
 requestAnimationFrame(()=>target.scrollIntoView({block:'nearest',inline:'nearest',behavior:'auto'}))
}
const requestClose=()=>{if(props.dismissible)emit('update:modelValue',false)}
function backdrop(e){if(e.target!==panel.value)return;const r=panel.value.getBoundingClientRect();if(e.clientX<r.left||e.clientX>r.right||e.clientY<r.top||e.clientY>r.bottom)requestClose()}
function release(){releaseScroll?.();releaseScroll=null}
watch(()=>props.modelValue,async open=>{
 const revision=++cycle;await nextTick();if(revision!==cycle)return;
 const el=panel.value;if(!el)return;
 el.getAnimations().forEach(a=>a.cancel());el.classList.remove('is-closing');
 if(open){
  syncViewport()
  if(!el.open){returnFocus=document.activeElement;releaseScroll=lockBodyScroll();el.showModal();el.focus();}
  tween(el,[{opacity:.6,transform:matchMedia('(min-width:920px)').matches?'translateY(12px) scale(.985)':'translateY(38px) scale(.99)'},{opacity:1,transform:'translateY(0) scale(1)'}],{duration:380});
 }else if(el.open){
  el.classList.add('is-closing');
  const a=tween(el,[{opacity:1,transform:'translateY(0) scale(1)'},{opacity:0,transform:'translateY(24px) scale(.99)'}],{duration:220,fill:'forwards'});
  await settle([a]);if(revision!==cycle)return;
  el.close();el.classList.remove('is-closing');release();emit('closed');returnFocus?.focus?.({preventScroll:true});
 }
},{immediate:true})
watch(()=>[props.title,props.subtitle],()=>{if(props.modelValue)tween(body.value,[{opacity:.4,transform:'translateY(5px)'},{opacity:1,transform:'translateY(0)'}],{duration:240})},{flush:'post'})
const preference=()=>{if(motionPreference.matches)panel.value?.getAnimations({subtree:true}).forEach(a=>a.cancel())}
motionPreference.addEventListener('change',preference)
const onViewportChanged=()=>syncViewport()
window.addEventListener('resize',onViewportChanged,{passive:true})
window.visualViewport?.addEventListener('resize',onViewportChanged,{passive:true})
tg()?.onEvent?.('viewportChanged',onViewportChanged)
onBeforeUnmount(()=>{cycle++;cancelAnimationFrame(viewportFrame);window.removeEventListener('resize',onViewportChanged);window.visualViewport?.removeEventListener('resize',onViewportChanged);tg()?.offEvent?.('viewportChanged',onViewportChanged);panel.value?.getAnimations({subtree:true}).forEach(a=>a.cancel());panel.value?.close();release();motionPreference.removeEventListener('change',preference)})
</script>
<style scoped>
.liquid-sheet{box-sizing:border-box;position:fixed;inset:auto 0 var(--fusion-viewport-bottom,0px);margin:0 auto;width:100%;max-width:600px;max-height:calc(var(--fusion-viewport-height,100dvh) - max(24px,env(safe-area-inset-top),var(--tg-content-safe-area-inset-top,0px)));padding:0;color:var(--m-text,#f0f1f3);background:radial-gradient(ellipse at 0% 0%,rgba(95,175,222,.15),transparent 45%),radial-gradient(ellipse at 100% 10%,rgba(82,149,212,.1),transparent 45%),var(--m-glass,rgba(26,30,40,.88));border:1px solid var(--m-line-strong,rgba(255,255,255,.12));border-bottom:0;border-radius:25px 25px 0 0;box-shadow:var(--m-shadow-sheet,0 18px 55px #0005),inset 0 1px 0 #d5eaff26;backdrop-filter:blur(16px) saturate(120%);-webkit-backdrop-filter:blur(16px) saturate(120%);overflow:auto;overscroll-behavior:contain;transform-origin:50% 100%}.liquid-sheet:focus-visible{outline:none}.liquid-sheet::backdrop{background:rgba(0,0,0,.42);backdrop-filter:blur(6px);-webkit-backdrop-filter:blur(6px);animation:scrim-in 220ms ease}.liquid-sheet.is-closing::backdrop{animation:scrim-out 220ms ease forwards}.liquid-sheet.is-closing{pointer-events:none}.sheet-inner{padding:12px 23px calc(23px + max(env(safe-area-inset-bottom),var(--tg-content-safe-area-inset-bottom,0px)))}.sheet-handle{height:4px;width:36px;margin:0 auto 17px;border-radius:4px;background:linear-gradient(90deg,#ffffff26,#ffffff70,#ffffff26)}.sheet-heading{display:flex;align-items:flex-start;justify-content:space-between;gap:18px;margin:0 0 22px}.sheet-heading h2{font-size:clamp(26px,7vw,32px);line-height:1.18;font-weight:650;letter-spacing:-.035em;margin:9px 0}.sheet-heading p{font-size:14px;color:var(--m-muted,#babfc8);line-height:1.65}.sheet-close{display:grid;place-items:center;width:44px;height:44px;flex:none;border:1px solid var(--m-line,#ffffff14);border-radius:50%;background:var(--m-highlight,#ffffff07);color:var(--m-muted,#babfc8)}.sheet-close:disabled{opacity:.35;cursor:wait}.sheet-content{min-width:0}
.sheet-contained{height:min(88vh,calc(var(--fusion-viewport-height,100dvh) - max(24px,env(safe-area-inset-top),var(--tg-content-safe-area-inset-top,0px))));max-height:calc(var(--fusion-viewport-height,100dvh) - max(24px,env(safe-area-inset-top),var(--tg-content-safe-area-inset-top,0px)));overflow:hidden}.sheet-contained .sheet-inner{display:flex;flex-direction:column;height:100%;min-height:0;padding-bottom:0}.sheet-contained .sheet-handle,.sheet-contained .sheet-heading{flex:none}.sheet-contained .sheet-heading{margin-bottom:16px}.sheet-contained .sheet-content{display:flex;flex:1 1 auto;min-height:0;overflow-x:hidden;overflow-y:auto;overscroll-behavior:contain;-webkit-overflow-scrolling:touch;touch-action:pan-y}.sheet-contained .sheet-content>*{flex:1 1 auto;min-height:0}
@media(min-width:920px){.sheet-contained{height:auto;max-height:calc(var(--fusion-viewport-height,100dvh) - 60px)}.sheet-contained .sheet-inner{height:auto;max-height:calc(var(--fusion-viewport-height,100dvh) - 60px)}}
@keyframes scrim-in{from{opacity:0}to{opacity:1}}@keyframes scrim-out{to{opacity:0}}
@media(min-width:920px){.liquid-sheet{inset:0;margin:auto;height:max-content;max-height:calc(100dvh - 60px);border-bottom:1px solid var(--m-line-strong);border-radius:25px}.sheet-handle{display:none}.sheet-inner{padding-top:23px}}
@supports not (backdrop-filter:blur(6px)){.liquid-sheet{background:var(--m-surface,#1b1d22)}}
@media(prefers-reduced-transparency:reduce){.liquid-sheet{background:var(--m-surface,#1b1d22);backdrop-filter:none}.liquid-sheet::backdrop{backdrop-filter:none}}
</style>
