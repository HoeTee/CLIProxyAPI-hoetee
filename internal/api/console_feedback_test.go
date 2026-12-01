package api

import (
	"os/exec"
	"testing"
)

func TestConsoleButtonTitlesAreRemovedWithoutLosingNames(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node unavailable")
	}
	fixture := `
const assert=require('node:assert/strict'),vm=require('node:vm'),fs=require('node:fs');
class Element {
 constructor(tag,attrs={},children=[]){this.nodeType=1;this.tagName=tag.toUpperCase();this.attrs={...attrs};this.childNodes=children;}
 getAttribute(name){return Object.hasOwn(this.attrs,name)?this.attrs[name]:null;}
 hasAttribute(name){return Object.hasOwn(this.attrs,name);}
 setAttribute(name,value){this.attrs[name]=String(value);}
 removeAttribute(name){delete this.attrs[name];}
 matches(selector){return selector==='button[title]'&&this.tagName==='BUTTON'&&this.hasAttribute('title');}
 querySelectorAll(selector){return this.childNodes.flatMap(child=>child.nodeType===1?[...(child.matches(selector)?[child]:[]),...child.querySelectorAll(selector)]:[]);}
}
const text=value=>({nodeType:3,textContent:value});
const icon=new Element('button',{title:'Refresh'});
const labelled=new Element('button',{title:'Outdated tooltip','aria-label':'Existing accessible name'});
const named=new Element('button',{title:'Save tooltip'},[text('Save')]);
const referenced=new Element('button',{title:'Logout tooltip','aria-labelledby':'logout-label'});
const image=new Element('button',{title:'Image tooltip'},[new Element('img',{alt:'Image accessible name'})]);
const decorative=new Element('button',{title:'Close'},[new Element('span',{'aria-hidden':'true'},[text('×')])]);
const nonbutton=new Element('span',{title:'Keep non-button title'});
const root=new Element('html',{},[icon,labelled,named,referenced,image,decorative,nonbutton]);
const observers=[];
class Observer {constructor(callback){this.callback=callback;observers.push(this);}observe(target,options){this.target=target;this.options=options;}}
const context={document:{documentElement:root},MutationObserver:Observer};vm.createContext(context);
vm.runInContext(fs.readFileSync('console_feedback.js','utf8'),context);
assert.equal(root.querySelectorAll('button[title]').length,0,'initial button tooltips remain');
assert.equal(icon.getAttribute('aria-label'),'Refresh','icon button lost its accessible name');
assert.equal(decorative.getAttribute('aria-label'),'Close','decorative glyph was treated as an accessible name');
assert.equal(labelled.getAttribute('aria-label'),'Existing accessible name','existing accessible label changed');
assert.equal(named.getAttribute('aria-label'),null,'visible button text was overridden');
assert.equal(referenced.getAttribute('aria-label'),null,'labelledby was overridden');
assert.equal(image.getAttribute('aria-label'),null,'image alternative name was overridden');
assert.equal(nonbutton.getAttribute('title'),'Keep non-button title','unrelated page title was removed');
assert.equal(observers.length,1);const observer=observers[0];assert.equal(observer.target,root);assert.equal(observer.options.subtree,true);assert.deepEqual(Array.from(observer.options.attributeFilter),['title']);
vm.runInContext('installConsoleButtonTitleSuppression()',context);assert.equal(observers.length,1,'duplicate tooltip observers were installed');
const inserted=new Element('button',{title:'Theme'}),container=new Element('div',{},[inserted]);root.childNodes.push(container);
observer.callback([{type:'childList',addedNodes:[container]}]);assert.equal(inserted.getAttribute('title'),null);assert.equal(inserted.getAttribute('aria-label'),'Theme','new icon button lost its accessible name');
labelled.setAttribute('title','React changed tooltip');observer.callback([{type:'attributes',target:labelled,attributeName:'title'}]);assert.equal(labelled.getAttribute('title'),null,'React-updated tooltip returned');assert.equal(labelled.getAttribute('aria-label'),'Existing accessible name');
observer.callback([{type:'attributes',target:labelled,attributeName:'title'}]);assert.equal(observers.length,1,'removing a title caused another observer');
`
	if output, err := exec.Command(node, "-e", fixture).CombinedOutput(); err != nil {
		t.Fatalf("button title accessibility failed: %v\n%s", err, output)
	}
}
