import { request } from '$lib/api';
import { priority } from './plan';

export type Named = {id:string; name:string};
export type List = Named & { entries:string[]; subdomains?:boolean };
export type Group = Named & { members:string[]; selected?:string };
export type Device = Named & { ip?:string; mac?:string };
export type Exit = {via:string; backup?:string; allowDirect?:boolean};
export type Rule = Named & Exit & {
	scope:keyof typeof priority; value?:string; disabled?:boolean;
	allSites?:boolean; lists?:string[]; extra?:string[]; except?:string[];
	dns?:string; protocol?:string; ports?:{from:number;to:number}[];
};
export type Draft = {
	revision:number; default:Exit; devices:Device[]; sources:Named[];
	servers:(Named & {source?:string})[]; groups:Group[]; lists:List[]; rules:Rule[]; exceptions:string[];
};
export type Decision = { route:string; reason:string; dns?:string; rule?:string; shadowed?:string[] };
export type Review = {token:string} & (
	{list:List; rules:string[]; duplicates:number; estimatedBytes:number; binary:boolean} |
	{source:Named; changes:(Named & {action:string;transport?:string; security?:string;flow?:string})[]}
);
export type Health = { online:boolean; latency:number; udp:boolean };
const root = '/api/modules/routing/';
function post<T>(path:string, value:unknown, method='POST') {
	return request<T>(root+path, {method,body:JSON.stringify(value)});
}
export function normalize(data:Draft):Draft {
	return { ...data, devices:data.devices??[], sources:data.sources??[], servers:data.servers??[],
		lists:data.lists??[],groups:data.groups??[],exceptions:data.exceptions??[],
		rules:(data.rules??[]).sort((a,b)=>priority[a.scope]-priority[b.scope]) };
}
export const routing = {
	load:()=>request<Draft>(root+'draft'),
	save:(draft:Draft)=>post<Draft>('draft',draft,'PUT'),
	import:(revision:number,source:string,name:string,input:string)=>post<Review>('import/preview',{revision,source,name,input}),
	list:(revision:number,values:{id:string;name:string;text?:string;file?:string;url?:string;subdomains?:boolean})=>post<Review>('lists/preview',{revision,...values}),
	confirm:(review:Review)=>post<Draft>(('list' in review?'lists':'import')+'/confirm',{token:review.token}),
	check:(draft:Draft,query:{client:string;mac:string;policy:string;target:string;protocol:string;port:number;servers:Record<string,Health>})=>post<Decision>('preview',{draft,query})
};
export const uid = ()=>Array.from(crypto.getRandomValues(new Uint8Array(16)),b=>b.toString(16).padStart(2,'0')).join('');
export const scopes = {all:'Все устройства',device:'Устройство',network:'Подсеть',policy:'Политика Keenetic'};
export const reasons:Record<string,string> = {
	local:'Локальная сеть',exception:'Общее исключение',default:'Нет подходящего правила',
	match:'Первое подходящее правило',backup:'Основной сервер недоступен, выбран резервный',
	unavailable:'Нет доступного сервера для этого протокола'
};
export const changes:Record<string,string> = {added:'Добавится',updated:'Обновится',unchanged:'Без изменений',removed:'Удалится'};
export const actions:Named[] = [{id:'direct',name:'Напрямую'},{id:'block',name:'Заблокировать'}];
export const nameOf = (items:Named[],id?:string)=>items.find(item=>item.id===id)?.name??id??'';
export function replace<T extends Named>(items:T[],entry:T){
	const i=items.findIndex(v=>v.id===entry.id);
	items[i<0?items.length:i]=entry;
}
export async function encodeFile(file:File){
	if(file.size>256*1024)throw Error('Размер файла не должен превышать 256 КиБ.');
	const bytes=new Uint8Array(await file.arrayBuffer());
	let data='';
	for(let i=0;i<bytes.length;i+=8192)data+=String.fromCharCode(...bytes.subarray(i,i+8192));
	return btoa(data);
}
