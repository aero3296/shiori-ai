import type { Item } from './types'
export type Folder = {id:number,name:string,parent:number|null}
export type Book = Item & {folder:number|null, local:boolean, body?:string}
export type DuplicateInfo = {id:number,title:string,url:string,status:string}
export type Settings = {source:string,provider:'ollama'|'compatible'|'offline'|'demo',endpoint:string,model:string,has_access:boolean,has_key:boolean,allow_remote:boolean,allow_compatible:boolean,demo:boolean}
export type Draft = Settings & {access:string,key:string}
export type Edit = {title:string,tags:string[],category:string,folder:number|null,url:string,manual?:boolean,body?:string,reanalyze?:boolean}
export type Action = {action:'delete'|'analyze'|'move'|'tag'|'untag'|'renameTag'|'deleteTag'|'createFolder'|'moveFolder'|'renameFolder'|'deleteFolder',ids?:number[],id?:number,parent?:number|null,name?:string,tag?:string}
// App handles API, confirmation, busy/errors/close. No inline styles or external assets.
// CSS tokens provided by theme.css: --bg --panel --ink --muted --line --accent --soft
// data-theme="dark" on html. Chinese UI 拾页. Vue3 strict TS, no extra deps.
