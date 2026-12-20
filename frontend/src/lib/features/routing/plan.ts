export const priority = { device: 0, network: 1, policy: 2, all: 3 };

export function ipv4(text: string): number | undefined {
	const parts = text.split('.');
	if (parts.length !== 4 || parts.some(p => !/^(0|[1-9]\d{0,2})$/.test(p) || Number(p) > 255)) return;
	return parts.reduce((n, p) => n * 256 + Number(p), 0);
}

export const catalog = [
	['Видео','YouTube','youtube.com youtu.be googlevideo.com'],['Видео','Netflix','netflix.com'],['Видео','TikTok','tiktok.com'],
	['Общение','Telegram','telegram.org t.me'],['Общение','Discord','discord.com'],['Общение','WhatsApp','whatsapp.com'],
	['Нейросети','ChatGPT','chatgpt.com'],['Нейросети','Claude','claude.ai'],['Нейросети','Gemini','gemini.google.com'],
];
export function words(s:string) { return s.toLowerCase().split(/[\s,]+/).filter(Boolean); }
export function validPorts(s:string) {
	return words(s).every(v=>/^\d{1,5}(-\d{1,5})?$/.test(v) && inPort(v,Number(v.split('-')[0])) && Number(v.split('-').pop())<=65535);
}
export function inPort(s:string,port:number) {
	const [a,b=a]=s.split('-').map(Number);
	return a>0 && a<=port && port<=b;
}
