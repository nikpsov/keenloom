<script lang="ts">
	import Icon from '$lib/components/ui/Icon.svelte';
	import Modal from '$lib/components/ui/Modal.svelte';

	/**
	 * Модальное окно поддержки проекта («Улучшить проект») со ссылками на донат и реферальные сервисы.
	 * Модальное окно поддержки проекта («Поддержать проект») со ссылками на донат, GitHub и реферальные сервисы.
	 */
	let { open = $bindable(false) }: { open: boolean } = $props();
</script>

<Modal bind:open title="🚀 Улучшить проект" subtitle="Поддержка разработки keenloom" width="560px">
<Modal bind:open title="🚀 Поддержать проект" subtitle="Поддержка разработки keenloom" width="560px">
	<div class="kl-dialog-body">
		<div class="rounded-[var(--radius-md)] border border-accent-border bg-accent-soft px-4 py-3 text-[13.5px] leading-relaxed text-text">
			<p class="m-0">
				<strong>keenloom</strong> развивается как открытый проект. Ваша поддержка идёт на оплату
				подписок для ИИ, который помогает писать этот код, и мне на кофе — чтобы хватало сил не
				только тестировать всё это по ночам, но и воплощать новые идеи в жизнь ☕
				<strong>keenloom</strong> — открытый проект. Поддержка помогает оплачивать инструменты
				разработки, тестировать обновления и развивать новые функции ☕
			</p>
		</div>

		<section class="flex flex-col gap-2">
			<h3 class="m-0 text-[12px] font-bold uppercase tracking-[0.06em] text-muted">
				Поддержать напрямую
			</h3>
			<div class="kl-support-card kl-support-card-primary">
				<div class="min-w-0 flex-1">
					<div class="flex items-center gap-2 flex-wrap">
						<span class="font-semibold text-[14px] text-text">ЮMoney (YooMoney)</span>
						<span class="kl-badge kl-badge-blue">Донат</span>
					</div>
					<div class="text-[12.5px] text-muted mt-0.5">
						Перевод на поддержку проекта, ИИ-подписки и ночной кофе
					</div>
				</div>
				<div class="kl-support-actions">
					<a
						href="https://yoomoney.ru/to/4100119711183057"
						target="_blank"
						rel="noopener noreferrer"
						class="kl-btn kl-btn-sm"
					>
						<span>Открыть</span>
						<Icon name="external" size={13} />
					</a>
				</div>
			</div>
		</section>

		<section class="flex flex-col gap-2">
			<h3 class="m-0 text-[12px] font-bold uppercase tracking-[0.06em] text-muted">
				Помочь на GitHub
			</h3>
			<div class="kl-support-card">
				<div class="min-w-0 flex-1">
					<div class="font-semibold text-[14px] text-text">Звезда и обратная связь</div>
					<div class="text-[12.5px] text-muted mt-0.5">
						Поставьте звезду репозиторию, сообщите об ошибке или предложите новую функцию в Issues
					</div>
				</div>
				<div class="kl-support-actions">
					<a
						href="https://github.com/nikpsov/keenloom"
						target="_blank"
						rel="noopener noreferrer"
						class="kl-btn kl-btn-sm"
					>
						<span>★ GitHub</span>
						<Icon name="external" size={13} />
					</a>
					<a
						href="https://github.com/nikpsov/keenloom/issues"
						target="_blank"
						rel="noopener noreferrer"
						class="kl-btn kl-btn-sm"
					>
						<span>Issues</span>
						<Icon name="external" size={13} />
					</a>
				</div>
			</div>
		</section>

		<section class="flex flex-col gap-2">
			<div class="flex items-baseline justify-between gap-2 flex-wrap">
				<h3 class="m-0 text-[12px] font-bold uppercase tracking-[0.06em] text-muted">
					Полезные сервисы · реферальная помощь
				</h3>
				<span class="text-[11.5px] text-faint">Выбираете нужное — помогаете проекту</span>
			</div>

			<div class="kl-support-card">
				<div class="min-w-0 flex-1">
					<div class="font-semibold text-[14px] text-text">
						VPN с обходом белых списков
					</div>
					<div class="text-[12.5px] text-muted mt-0.5">
						Безлимитный трафик и работа при ограничениях по белым спискам
					</div>
				</div>
				<div class="kl-support-actions">
					<a
						href="https://app.nightproxy.space/login?ref=refpAh3w9GH"
						target="_blank"
						rel="noopener noreferrer"
						class="kl-btn kl-btn-sm"
					>
						<span>Сайт</span>
						<Icon name="external" size={13} />
					</a>
					<a
						href="https://t.me/VPNNihgts_bot?start=refpAh3w9GH"
						target="_blank"
						rel="noopener noreferrer"
						class="kl-btn kl-btn-sm"
					>
						<span>Telegram</span>
						<Icon name="external" size={13} />
					</a>
				</div>
			</div>

			<div class="kl-support-card">
				<div class="min-w-0 flex-1">
					<div class="font-semibold text-[14px] text-text">
						Карта для зарубежных покупок
					</div>
					<div class="text-[12.5px] text-muted mt-0.5">
						Оплата иностранных сервисов, подписок и покупок за рубежом
					</div>
				</div>
				<div class="kl-support-actions">
					<a
						href="https://platipomiru.com/?code=GJWMXN42"
						target="_blank"
						rel="noopener noreferrer"
						class="kl-btn kl-btn-sm"
					>
						<span>Открыть</span>
						<Icon name="external" size={13} />
					</a>
				</div>
			</div>
		</section>
	</div>

	{#snippet footer()}
		<span class="text-[12px] text-faint">Спасибо, что пользуетесь keenloom</span>
		<button type="button" class="kl-btn" onclick={() => (open = false)}>Закрыть</button>
	{/snippet}
</Modal>

<style>
	.kl-support-card {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		padding: 12px 14px;
		border-radius: var(--radius-md);
		border: 1px solid var(--border);
		background: var(--surface-2);
		color: var(--text);
	}

	.kl-support-card-primary {
		border-color: var(--accent-border);
	}

	.kl-support-actions {
		display: flex;
		align-items: center;
		justify-content: flex-end;
		gap: 6px;
		flex-shrink: 0;
		flex-wrap: wrap;
	}

	@media (max-width: 520px) {
		.kl-support-card {
			flex-direction: column;
			align-items: stretch;
			gap: 10px;
		}

		.kl-support-actions {
			justify-content: flex-end;
		}
	}
</style>
