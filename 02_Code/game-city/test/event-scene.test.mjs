import test from 'node:test';
import assert from 'node:assert/strict';
import {readFile} from 'node:fs/promises';
import * as THREE from 'three';
import {createEventScene,validateEventScene,EVENT_SCENE_LIMITS} from '../runtime/event-scene.js';

// Labels draw on a canvas; tests only need a stand-in that records nothing.
globalThis.document??={createElement:()=>({width:0,height:0,getContext:()=>({measureText:()=>({width:120}),beginPath(){},roundRect(){},fill(){},fillText(){}})})};
const demo=JSON.parse(await readFile(new URL('../../web/scenes/demo-concert.json',import.meta.url),'utf8'));
const project=(lng,lat)=>new THREE.Vector3((lng-71.43056)*69900,0,-(lat-51.12822)*111320);

test('demo event scene is marked as fiction and builds from config only',()=>{
  assert.equal(demo.demo,true);assert.match(demo.note,/Вымышленное/);
  const s=createEventScene(demo,project);
  assert.ok(s.group.children.length>20&&s.group.children.length<120,'bounded number of objects');
  const st=s.stats();assert.ok(st.eventCrowd>2000&&st.eventCrowd<=EVENT_SCENE_LIMITS.crowd);
  assert.ok(Math.abs(s.focus.target.x-s.group.position.x)<1e-6);
  s.update(12.5,2,false);s.update(0,1,true);
  s.destroy();assert.equal(s.group.parent,null);
});

test('invalid scene configs are rejected',()=>{
  assert.throws(()=>validateEventScene(null));
  assert.throws(()=>validateEventScene({anchor:[71,51],territory:[[0,0],[1,1]]}));
  assert.throws(()=>validateEventScene({anchor:[71,51],territory:[[0,0],[1,0],[0,1]],zones:Array(9).fill({polygon:[[0,0],[1,0],[0,1]]})}));
});

test('far away only the event title is left; close up the zones appear without overlapping',()=>{
  const s=createEventScene(demo,project),camera=new THREE.PerspectiveCamera(45,375/812,1,50000);
  const look=(offset)=>{camera.position.copy(s.focus.target).add(offset);camera.lookAt(s.focus.target);camera.updateMatrixWorld();s.group.updateMatrixWorld(true);s.update(1,1,true,camera);};
  look(new THREE.Vector3(-1200,1400,1800));
  assert.equal(s.stats().eventLabels,1,'from a distance the title alone');
  look(s.focus.offset.clone().multiplyScalar(.9));
  const near=s.stats().eventLabels;
  assert.ok(near>1,'zones and gates come back close up');
  // Whatever is visible does not overlap on screen.
  const P=camera.projectionMatrix.elements,boxes=[];
  s.group.traverse(o=>{if(o.userData.label&&o.visible){const v=o.position.clone().applyMatrix4(s.group.matrixWorld).project(camera),hx=o.scale.x*P[0]/2,hy=o.scale.y*P[5]/2;boxes.push([v.x-hx,v.x+hx,v.y-hy,v.y+hy]);}});
  for(let i=0;i<boxes.length;i++)for(let j=i+1;j<boxes.length;j++){const a=boxes[i],b=boxes[j];assert.ok(!(a[0]<b[1]&&a[1]>b[0]&&a[2]<b[3]&&a[3]>b[2]),'labels overlap');}
  s.destroy();
});
