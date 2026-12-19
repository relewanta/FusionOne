<template><span ref="host" class="animated-value"></span></template>
<script setup>
import { onMounted, onBeforeUnmount, ref, watch } from 'vue'
import { createNumber, updateNumber, motionPreference } from './numberMotion'
const props=defineProps({value:{type:[String,Number],required:true}})
const host=ref(null)
let node
const update=(animate=true)=>{if(node)updateNumber(node,String(props.value),animate)}
const preference=()=>update(false)
onMounted(()=>{node=createNumber(String(props.value));host.value.append(node);motionPreference.addEventListener('change',preference)})
watch(()=>props.value,()=>update(),{flush:'post'})
onBeforeUnmount(()=>{motionPreference.removeEventListener('change',preference);node?.getAnimations({subtree:true}).forEach(a=>a.cancel())})
</script>
<style scoped>.animated-value{display:inline-block;font:inherit;letter-spacing:inherit;color:inherit;vertical-align:baseline;white-space:nowrap}</style>

<style>@import "./numberMotion.css";</style>
