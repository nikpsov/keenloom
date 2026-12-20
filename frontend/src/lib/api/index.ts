export { APIError, request, uploadFormData } from './client';
export * from './types';
export * from './routing';

import { hubApi } from './hub';
import { routingApi } from './routing';
import { systemApi } from './system';
import { vkTurnApi } from './vkturn';

export { hubApi, routingApi, systemApi, vkTurnApi };

/**
 * Единый фасад API для обратной совместимости импортов (`import { api } from '$lib/api'`).
 * Позволяет обращаться как к `api.*`, так и к доменным клиентам `systemApi` / `vkTurnApi` / `hubApi` / `routingApi`.
 */
export const api = {
	...systemApi,
	...vkTurnApi,
	...hubApi,
	...routingApi
};
