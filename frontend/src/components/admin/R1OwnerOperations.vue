<template>
  <section class="ops" aria-labelledby="canonical-operations-title">
    <p v-if="error" class="banner error" role="alert">{{ error }}</p>
    <div v-if="commandNotice" class="command-notice" role="status">
      <AdminIcon
        :name="
          commandNotice.preview
            ? 'info'
            : commandNotice.pending
              ? 'clock'
              : 'check-circle'
        "
        :size="20"
        aria-hidden="true"
      />
      <div>
        <strong>{{ commandNotice.title }}</strong>
        <p>{{ commandNotice.message }}</p>
      </div>
      <button
        type="button"
        aria-label="Закрыть сообщение"
        @click="commandNotice = null"
      >
        ×
      </button>
    </div>
    <header v-if="!compact" class="ops-top">
      <div>
        <h2 id="canonical-operations-title">
          {{ title || 'Состояние и обслуживание' }}
        </h2>
        <p>
          Сводка построена по текущей выборке. Доступность Panel, Node и
          физическое подключение здесь не проверяются.
        </p>
      </div>
      <button
        class="ad-button ad-secondary"
        :disabled="loading"
        @click="$emit('reload', selectedUser)"
        aria-label="Обновить данные"
      >
        {{ loading ? 'Обновляем…' : 'Обновить' }}
      </button>
    </header>

    <div v-if="!compact" class="summary" aria-label="Сводка текущих операций">
      <div>
        <span>Требуют внимания</span><strong>{{ attentionCount }}</strong>
      </div>
      <div>
        <span>VPN на автопроверке</span
        ><strong>{{ automaticVPN.length }}</strong>
      </div>
      <div>
        <span>Платежи на разбор</span
        ><strong>{{ pendingPayments.length + pendingRefunds.length }}</strong>
      </div>
      <div class="summary-unknown">
        <span>Состояние внешних служб</span
        ><strong>Не проверяется здесь</strong>
      </div>
    </div>

    <form v-if="!compact" class="user-filter" @submit.prevent="searchUsers">
      <label
        >Найти пользователя для просмотра его операций
        <div class="lookup">
          <input
            v-model.trim="userQuery"
            type="search"
            maxlength="256"
            placeholder="Имя, email, Telegram ID или UUID"
            @input="searchUsers"
          /><button class="ad-button ad-secondary" :disabled="userSearchBusy">
            Найти
          </button>
        </div>
      </label>
      <p v-if="userSearchError" role="alert">{{ userSearchError }}</p>
      <ul
        v-if="userMatches.length"
        class="user-results"
        aria-label="Результаты поиска пользователей"
      >
        <li v-for="candidate in userMatches" :key="candidate.id">
          <span
            ><strong>{{ userTitle(candidate) }}</strong
            ><small>{{ userSecondary(candidate) }}</small></span
          ><button
            class="ad-button ad-secondary"
            type="button"
            @click="selectUser(candidate)"
          >
            Показать операции
          </button>
        </li>
      </ul>
      <p v-if="selectedUser" class="selected-user">
        Показаны данные выбранного пользователя.
        <button type="button" class="link-button" @click="clearUser">
          Сбросить выбор
        </button>
      </p>
    </form>

    <label v-if="sections.length > 1" class="mobile-nav"
      >Перейти в раздел<select v-model="section">
        <option v-for="item in sections" :key="item.id" :value="item.id">
          {{ item.label }}
        </option>
      </select></label
    >
    <nav
      v-if="sections.length > 1"
      class="section-nav"
      aria-label="Разделы операций"
    >
      <button
        v-for="item in sections"
        :key="item.id"
        :aria-current="section === item.id ? 'page' : undefined"
        @click="section = item.id"
      >
        {{ item.label
        }}<span v-if="item.count !== undefined">{{ item.count }}</span>
      </button>
    </nav>
    <div
      v-if="
        paymentSearchQuery === undefined &&
        ['issues', 'payments', 'vpn', 'history'].includes(section)
      "
      class="list-tools"
    >
      <label v-if="paymentSearchQuery === undefined"
        >Поиск в загруженных записях<input
          v-model.trim="listQuery"
          type="search"
          placeholder="Состояние, дата или идентификатор" /></label
      ><label
        >Записей на странице<select v-model.number="pageSize">
          <option :value="10">10</option>
          <option :value="20">20</option>
          <option :value="50">50</option>
        </select></label
      >
    </div>

    <section
      v-if="section === 'overview'"
      class="section-content"
      aria-labelledby="overview-title"
    >
      <h3 id="overview-title">Что требует внимания</h3>
      <p class="muted">
        Показаны актуальные незавершённые записи из API. Нулевой результат
        относится только к этой ограниченной выборке.
      </p>
      <div v-if="!attentionCount" class="empty">
        <strong>В текущей выборке нет операций, требующих решения</strong
        ><span
          >Внешние службы и физическое VPN-подключение этой страницей не
          проверяются.</span
        >
      </div>
      <ul v-else-if="actionableVPN.length" class="compact-list">
        <li
          v-for="row in actionableVPN.slice(0, 5)"
          :key="`vpn-${row.identity_id}`"
          class="vpn-operation"
        >
          <span
            ><strong>{{ operationTitle(row) }}</strong
            ><small>{{ operationReason(row) }}</small
            ><small>{{ operationValues(row) }}</small
            ><small class="auto-status">{{ automaticStatus(row) }}</small></span
          ><button
            v-if="
              row.phase === 'unknown' &&
              row.check_status === 'state_conflict' &&
              data.actions?.includes('resolve_native_unknown')
            "
            class="ad-button ad-secondary"
            @click="prepareNativeResolution(row)"
          >
            Проверить Panel ещё раз</button
          ><button
            v-else-if="
              row.phase === 'unknown' &&
              row.last_safe_error ===
                'native_panel_stock_observation_disabled' &&
              data.actions?.includes('resolve_native_unknown')
            "
            class="ad-button ad-secondary"
            @click="prepareNativeResolution(row)"
          >
            Проверить результат Panel (T-092)</button
          ><button
            v-else-if="row.check_status === 'previous_state_confirmed'"
            class="ad-button ad-secondary"
            disabled
          >
            Применение запланировано</button
          ><button
            v-else-if="row.phase !== 'unknown'"
            class="ad-button ad-secondary"
            @click="openMaintenance('retry_projection', row)"
          >
            Открыть операцию
          </button>
          <details>
            <summary>Технические сведения</summary>
            <code
              >Пользователь {{ row.user_id }} · identity {{ row.identity_id }} ·
              поколения {{ row.applied_generation }}/{{
                row.desired_generation
              }}
              · попытка {{ row.attempt_id || 'не указана' }}</code
            >
          </details>
        </li>
        <li
          v-for="row in pendingPayments.slice(0, 5)"
          :key="`payment-${row.id}`"
        >
          <span
            ><strong
              >{{ orderKind(row.kind) }} · {{ orderState(row.state) }}</strong
            ><small
              >{{ money(row.amount_minor) }} ₽ ·
              {{ shortID(row.user_id) }}</small
            ></span
          ><button
            v-if="
              ['paid', 'access_pending'].includes(row.state) &&
              data.actions?.includes('retry_paid')
            "
            class="ad-button ad-secondary"
            @click="preparePaidRetry(row)"
          >
            Подготовить повтор выдачи</button
          ><button
            v-else
            class="ad-button ad-secondary"
            @click="preparePaymentReview(row)"
          >
            Открыть разбор
          </button>
        </li>
        <li v-for="row in pendingRefunds.slice(0, 5)" :key="`refund-${row.id}`">
          <span
            ><strong>Возврат · {{ refundState(row.state) }}</strong
            ><small
              >{{ money(row.amount_minor) }} ₽ · пользователь
              {{ shortID(row.user_id) }} · {{ dateTime(row.created_at) }}</small
            ><small>{{ refundProblemReason(row) }}</small></span
          ><button
            v-if="data.actions?.includes('refund_confirm')"
            class="ad-button ad-secondary"
            @click="prepareRefundConfirmation(row)"
          >
            Подготовить сверку возврата
          </button>
        </li>
      </ul>
      <p v-if="automaticVPN.length" class="auto-queue-note" role="status">
        {{ automaticVPN.length }} VPN-операции проверяются автоматически.
        Вмешательство не требуется.
      </p>
    </section>

    <section
      v-else-if="section === 'issues'"
      class="section-content"
      aria-labelledby="issues-title"
    >
      <h3 id="issues-title">Текущие проблемы</h3>
      <h4>VPN-доставка</h4>
      <p v-if="automaticVPN.length" class="auto-queue-note" role="status">
        {{ automaticVPN.length }} VPN-операции проверяются автоматически.
        Вмешательство не требуется.
      </p>
      <div v-if="!actionableVPN.length" class="empty">
        <strong>Нет VPN-операций, требующих вашего решения</strong
        ><span v-if="!automaticVPN.length">Незавершённых операций нет.</span>
      </div>
      <div v-else-if="!filteredVPN.length" class="empty">
        <strong>Поиск не нашёл VPN-операции, требующие решения</strong>
        <button
          class="ad-button ad-secondary"
          type="button"
          @click="listQuery = ''"
        >
          Сбросить поиск
        </button>
      </div>
      <div v-else-if="!pageVPN.length" class="empty">
        <strong>На этой странице записей нет</strong>
        <button class="ad-button ad-secondary" type="button" @click="page = 0">
          Показать первую страницу
        </button>
      </div>
      <ul v-else-if="actionableVPN.length" class="compact-list">
        <li v-for="row in pageVPN" :key="row.identity_id" class="vpn-operation">
          <div class="vpn-copy">
            <strong>{{ operationTitle(row) }}</strong><small>{{
              operationReason(row)
            }}</small
            ><small>{{ operationValues(row) }}</small
            ><small class="auto-status">{{ automaticStatus(row) }}</small>
          </div>
          <button
            v-if="
              row.phase === 'unknown' &&
              row.check_status === 'state_conflict' &&
              data.actions?.includes('resolve_native_unknown')
            "
            class="ad-button ad-secondary"
            @click="prepareNativeResolution(row)"
          >
            Проверить Panel ещё раз</button
          ><button
            v-else-if="
              row.phase === 'unknown' &&
              row.last_safe_error ===
                'native_panel_stock_observation_disabled' &&
              data.actions?.includes('resolve_native_unknown')
            "
            class="ad-button ad-secondary"
            @click="prepareNativeResolution(row)"
          >
            Проверить результат Panel (T-092)</button
          ><button
            v-else-if="row.check_status === 'previous_state_confirmed'"
            class="ad-button ad-secondary"
            disabled
          >
            Применение запланировано</button
          ><button
            v-else-if="
              row.phase !== 'unknown' &&
              data.actions?.includes('retry_projection')
            "
            class="ad-button ad-secondary"
            @click="openMaintenance('retry_projection', row)"
          >
            Открыть операцию
          </button>
          <details>
            <summary>Технические сведения</summary>
            <code
              >Пользователь {{ row.user_id }} · identity {{ row.identity_id }} ·
              поколение {{ row.applied_generation }}/{{ row.desired_generation
              }}<span v-if="row.attempt_id">
                · попытка {{ row.attempt_id }}</span
              ></code
            >
            <p v-if="row.last_safe_error">
              Внутренняя причина: <code>{{ row.last_safe_error }}</code>
            </p>
            <p>
              Создана {{ dateTime(row.attempt_started_at)
              }}<span v-if="row.last_check_at">
                · последняя проверка {{ dateTime(row.last_check_at) }}</span
              ><span v-if="row.next_check_at">
                · следующий повтор {{ dateTime(row.next_check_at) }}</span
              >
            </p>
          </details>
        </li>
      </ul>
      <p v-if="attentionCount && !actionableVPN.length" class="muted">
        Другие записи, требующие решения, находятся в разделе «Текущие
        проблемы».
      </p>
      <p
        v-if="section === 'issues' && filteredVPN.length > pageSize"
        class="pagination"
      >
        <button
          class="ad-button ad-secondary"
          :disabled="page === 0"
          @click="page--"
        >
          Назад</button
        ><span
          >Страница {{ page + 1 }} из
          {{ Math.ceil(filteredVPN.length / pageSize) }}</span
        ><button
          class="ad-button ad-secondary"
          :disabled="(page + 1) * pageSize >= filteredVPN.length"
          @click="page++"
        >
          Дальше
        </button>
      </p>
      <h4>Платёжные операции</h4>
      <div
        v-if="!pendingPayments.length && !pendingRefunds.length"
        class="empty"
      >
        <strong>Нет незавершённых платёжных операций</strong>
      </div>
      <div
        v-else-if="pendingPayments.length && !filteredPayments.length"
        class="empty"
      >
        Поиск не нашёл платёжные операции.
        <button
          class="ad-button ad-secondary"
          type="button"
          @click="listQuery = ''"
        >
          Сбросить поиск
        </button>
      </div>
      <div
        v-else-if="pendingPayments.length && !pagePayments.length"
        class="empty"
      >
        На этой странице платёжных операций нет.
        <button class="ad-button ad-secondary" type="button" @click="page = 0">
          Показать первую страницу
        </button>
      </div>
      <ul v-else-if="pendingPayments.length" class="compact-list">
        <li v-for="row in pagePayments" :key="row.id">
          <span
            ><strong
              >{{ orderKind(row.kind) }} · {{ orderState(row.state) }}</strong
            ><small
              >{{ money(row.amount_minor) }} ₽ · пользователь
              {{ shortID(row.user_id) }}</small
            ><small
              >{{ paymentProblemReason(row) }} ·
              {{ dateTime(row.created_at) }}</small
            ></span
          ><button
            v-if="
              ['paid', 'access_pending'].includes(row.state) &&
              data.actions?.includes('retry_paid')
            "
            class="ad-button ad-secondary"
            @click="preparePaidRetry(row)"
          >
            Подготовить повтор выдачи</button
          ><button
            v-else
            class="ad-button ad-secondary"
            @click="preparePaymentReview(row)"
          >
            Открыть разбор
          </button>
          <details>
            <summary>Подробности платежа</summary>
            <code
              >Заказ {{ row.id }} · попытка
              {{ row.attempt_id || 'не создана' }} · статус провайдера
              {{ providerStatus(row.provider_status) }}</code
            >
          </details>
        </li>
      </ul>
      <p v-if="filteredPayments.length > pageSize" class="pagination">
        <button
          class="ad-button ad-secondary"
          :disabled="page === 0"
          @click="page--"
        >
          Назад</button
        ><span
          >Страница {{ page + 1 }} из
          {{ Math.ceil(filteredPayments.length / pageSize) }}</span
        ><button
          class="ad-button ad-secondary"
          :disabled="(page + 1) * pageSize >= filteredPayments.length"
          @click="page++"
        >
          Дальше
        </button>
      </p>
      <div
        v-if="pendingRefunds.length && !filteredRefunds.length"
        class="empty small-empty"
      >
        Поиск не нашёл запросы возврата.
        <button
          class="ad-button ad-secondary"
          type="button"
          @click="listQuery = ''"
        >
          Сбросить поиск
        </button>
      </div>
      <div
        v-else-if="pendingRefunds.length && !pageRefunds.length"
        class="empty small-empty"
      >
        На этой странице запросов возврата нет.
        <button class="ad-button ad-secondary" type="button" @click="page = 0">
          Показать первую страницу
        </button>
      </div>
      <ul v-else-if="pendingRefunds.length" class="compact-list">
        <li v-for="row in pageRefunds" :key="`refund-${row.id}`">
          <span
            ><strong>Возврат · {{ refundState(row.state) }}</strong
            ><small
              >{{ money(row.amount_minor) }} ₽ · пользователь
              {{ shortID(row.user_id) }} · {{ dateTime(row.created_at) }}</small
            ><small>{{ refundProblemReason(row) }}</small></span
          ><button
            v-if="data.actions?.includes('refund_confirm')"
            class="ad-button ad-secondary"
            @click="prepareRefundConfirmation(row)"
          >
            Подготовить сверку возврата
          </button>
          <details>
            <summary>Данные запроса</summary>
            <code
              >Заказ {{ row.order_id }} · запрос {{ row.id }} · попытка
              {{ row.attempt_id || 'не указана' }}</code
            >
          </details>
        </li>
      </ul>
      <p
        v-if="section === 'issues' && filteredRefunds.length > pageSize"
        class="pagination"
      >
        <button
          class="ad-button ad-secondary"
          :disabled="page === 0"
          @click="page--"
        >
          Назад</button
        ><span
          >Страница {{ page + 1 }} из
          {{ Math.ceil(filteredRefunds.length / pageSize) }}</span
        ><button
          class="ad-button ad-secondary"
          :disabled="(page + 1) * pageSize >= filteredRefunds.length"
          @click="page++"
        >
          Дальше
        </button>
      </p>
      <p v-if="pendingRefunds.length" class="muted">
        Есть {{ pendingRefunds.length }} незавершённых запросов возврата в
        текущей выборке. Подробности доступны в разделе «Платежи».
      </p>
    </section>

    <section
      v-else-if="section === 'payments'"
      class="section-content payment-operations-section"
      aria-labelledby="payments-title"
    >
      <h3 id="payments-title" class="payment-section-title">
        <span>Подписки, доп. устройства и возвраты</span>
        <AdminTooltip label="Как формируется список операций">
          Запрашивает /api/admin/operations. Там показываются заказы и возвраты,
          по которым нужно выполнить действие: например, выдать уже оплаченную
          подписку или проверить зависший платёж. Здесь только незавершённые
          заказы и возвраты; завершённые покупки в таблицу не попадают.
        </AdminTooltip>
      </h3>
      <div class="payment-table-controls">
        <span>{{ filteredPaymentEntries.length }} записей</span>
        <label>
          Строк на странице
          <select v-model.number="pageSize">
            <option :value="10">10</option>
            <option :value="20">20</option>
            <option :value="50">50</option>
          </select>
        </label>
      </div>
      <div
        v-if="!pendingPayments.length && !pendingRefunds.length"
        class="empty"
      >
        <strong>Нет заказов или возвратов, требующих действия</strong>
      </div>
      <div v-else-if="!filteredPaymentEntries.length" class="empty">
        Поиск не нашёл записей в этом разделе.
      </div>
      <div v-else class="payment-table-wrap">
        <table class="payment-table" role="table">
          <thead role="rowgroup">
            <tr>
              <th scope="col" role="columnheader">Операция</th>
              <th scope="col" role="columnheader">Состояние</th>
              <th scope="col" role="columnheader">Сумма</th>
              <th scope="col" role="columnheader">Дата</th>
              <th scope="col" role="columnheader">
                <span class="sr-only">Действие</span>
              </th>
            </tr>
          </thead>
          <tbody role="rowgroup">
            <tr v-for="entry in pagePaymentEntries" :key="entry.key" role="row">
              <td data-label="Операция" role="cell" class="payment-operation">
                <strong>{{ entry.title }}</strong>
                <small v-if="entry.kind === 'order'"
                  >Заказ · {{ shortID(entry.row.id) }}</small
                >
                <small v-else
                  >Запрос возврата · {{ shortID(entry.row.id) }}</small
                >
                <details class="payment-tech">
                  <summary>
                    <span>Технические сведения</span>
                    <AdminIcon
                      name="caret-down"
                      :size="17"
                      aria-hidden="true"
                    />
                  </summary>
                  <dl>
                    <div>
                      <dt>Пользователь</dt>
                      <dd>
                        <code>{{ entry.row.user_id }}</code>
                      </dd>
                    </div>
                    <template v-if="entry.kind === 'order'">
                      <div>
                        <dt>Заказ</dt>
                        <dd>
                          <code>{{ entry.row.id }}</code>
                        </dd>
                      </div>
                      <div>
                        <dt>Попытка оплаты</dt>
                        <dd>
                          <code>{{
                            entry.row.attempt_id || 'Не указана'
                          }}</code>
                        </dd>
                      </div>
                      <div>
                        <dt>Состояние попытки</dt>
                        <dd>{{ providerStatus(entry.row.attempt_state) }}</dd>
                      </div>
                      <div>
                        <dt>Ответ провайдера</dt>
                        <dd>{{ providerStatus(entry.row.provider_status) }}</dd>
                      </div>
                    </template>
                    <template v-else>
                      <div>
                        <dt>Заказ</dt>
                        <dd>
                          <code>{{ entry.row.order_id }}</code>
                        </dd>
                      </div>
                      <div>
                        <dt>Запрос возврата</dt>
                        <dd>
                          <code>{{ entry.row.id }}</code>
                        </dd>
                      </div>
                      <div>
                        <dt>Попытка оплаты</dt>
                        <dd>
                          <code>{{
                            entry.row.attempt_id || 'Не указана'
                          }}</code>
                        </dd>
                      </div>
                    </template>
                  </dl>
                </details>
              </td>
              <td data-label="Состояние" role="cell">
                <span class="payment-status">{{ entry.status }}</span>
              </td>
              <td data-label="Сумма" role="cell" class="payment-amount">
                {{ money(entry.row.amount_minor) }} ₽
              </td>
              <td data-label="Дата" role="cell">{{ dateTime(entry.date) }}</td>
              <td data-label="Действие" role="cell" class="payment-action">
                <button
                  v-if="
                    entry.kind === 'order' &&
                    ['paid', 'access_pending'].includes(entry.row.state) &&
                    data.actions?.includes('retry_paid')
                  "
                  class="ad-button ad-secondary"
                  @click="preparePaidRetry(entry.row)"
                >
                  Подготовить повтор выдачи
                </button>
                <button
                  v-else-if="entry.kind === 'order'"
                  class="ad-button ad-secondary"
                  @click="preparePaymentReview(entry.row)"
                >
                  Подготовить сверку
                </button>
                <button
                  v-else-if="data.actions?.includes('refund_confirm')"
                  class="ad-button ad-secondary"
                  @click="prepareRefundConfirmation(entry.row)"
                >
                  Подготовить сверку возврата
                </button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <p v-if="filteredPaymentEntries.length > pageSize" class="pagination">
        <button
          class="ad-button ad-secondary"
          :disabled="page === 0"
          @click="page--"
        >
          Назад</button
        ><span
          >Страница {{ page + 1 }} из
          {{ Math.ceil(filteredPaymentEntries.length / pageSize) }}</span
        ><button
          class="ad-button ad-secondary"
          :disabled="(page + 1) * pageSize >= filteredPaymentEntries.length"
          @click="page++"
        >
          Дальше
        </button>
      </p>
    </section>

    <section
      v-else-if="section === 'vpn'"
      class="section-content"
      aria-labelledby="vpn-title"
    >
      <h3 id="vpn-title">Доставка VPN</h3>
      <p class="muted">
        Поколение подтверждает только локальное состояние проекции, а не
        фактическое применение на Node.
      </p>
      <div v-if="!pendingVPN.length" class="empty">
        <strong>Нет незавершённых VPN-операций</strong>
      </div>
      <ul v-else class="compact-list">
        <li v-for="row in pageVPN" :key="row.identity_id" class="vpn-operation">
          <div class="vpn-copy">
            <strong>{{ operationTitle(row) }}</strong><small>{{
              operationReason(row)
            }}</small
            ><small>{{ operationValues(row) }}</small
            ><small class="auto-status">{{ automaticStatus(row) }}</small>
          </div>
          <button
            v-if="
              row.phase === 'unknown' &&
              row.check_status === 'state_conflict' &&
              data.actions?.includes('resolve_native_unknown')
            "
            class="ad-button ad-secondary"
            @click="prepareNativeResolution(row)"
          >
            Проверить Panel ещё раз</button
          ><button
            v-else-if="
              row.phase === 'unknown' &&
              row.last_safe_error ===
                'native_panel_stock_observation_disabled' &&
              data.actions?.includes('resolve_native_unknown')
            "
            class="ad-button ad-secondary"
            @click="prepareNativeResolution(row)"
          >
            Проверить результат Panel (T-092)</button
          ><button
            v-else-if="row.check_status === 'previous_state_confirmed'"
            class="ad-button ad-secondary"
            disabled
          >
            Применение запланировано</button
          ><button
            v-else-if="
              row.phase !== 'unknown' &&
              data.actions?.includes('retry_projection')
            "
            class="ad-button ad-secondary"
            @click="openMaintenance('retry_projection', row)"
          >
            Открыть операцию
          </button>
          <details>
            <summary>Технические сведения</summary>
            <code
              >Пользователь {{ row.user_id }} · identity {{ row.identity_id }} ·
              поколения {{ row.applied_generation }}/{{
                row.desired_generation
              }}
              · попытка {{ row.attempt_id || 'не указана' }}</code
            >
          </details>
        </li>
      </ul>
      <p
        v-if="section === 'vpn' && filteredVPN.length > pageSize"
        class="pagination"
      >
        <button
          class="ad-button ad-secondary"
          :disabled="page === 0"
          @click="page--"
        >
          Назад</button
        ><span
          >Страница {{ page + 1 }} из
          {{ Math.ceil(filteredVPN.length / pageSize) }}</span
        ><button
          class="ad-button ad-secondary"
          :disabled="(page + 1) * pageSize >= filteredVPN.length"
          @click="page++"
        >
          Дальше
        </button>
      </p>
      <h4>Запросы отзыва доступа</h4>
      <div v-if="!data.revokes?.length" class="empty small-empty">
        Нет запросов отзыва доступа
      </div>
      <ul v-else class="compact-list">
        <li v-for="row in pageRevokes" :key="row.command_id">
          <span
            ><strong>Запрошен отзыв конфигураций</strong
            ><small
              >{{ dateTime(row.requested_at) }} · пользователь
              {{ shortID(row.user_id) }}</small
            ></span
          ><button
            v-if="data.actions?.includes('revoke_case')"
            class="ad-button ad-secondary"
            @click="prepareRevokeAction(row)"
          >
            Проверить состояние
          </button>
          <details>
            <summary>Номер команды</summary>
            <code>{{ row.command_id }}</code>
          </details>
        </li>
      </ul>
      <p v-if="filteredRevokes.length > pageSize" class="pagination">
        <button
          class="ad-button ad-secondary"
          :disabled="page === 0"
          @click="page--"
        >
          Назад</button
        ><span
          >Страница {{ page + 1 }} из
          {{ Math.ceil(filteredRevokes.length / pageSize) }}</span
        ><button
          class="ad-button ad-secondary"
          :disabled="(page + 1) * pageSize >= filteredRevokes.length"
          @click="page++"
        >
          Дальше
        </button>
      </p>
    </section>

    <section
      v-else-if="section === 'sales'"
      class="section-content sales-section"
      aria-label="Управление продажами"
    >
      <p
        v-if="!salesPolicies.length"
        class="sales-control-unavailable"
        role="status"
      >
        Backend не вернул глобальную политику продаж `scope=all`; переключатель
        недоступен. Обновите состояние, а при повторе ошибки проверьте ответ
        `/admin/operations`.
        <button
          type="button"
          class="ad-button ad-secondary"
          :disabled="loading"
          @click="$emit('reload')"
        >
          {{ loading ? 'Обновляем…' : 'Повторить загрузку' }}
        </button>
      </p>
      <template v-else-if="data.actions?.includes('sales_change')">
        <div
          v-for="policy in salesPolicies"
          :key="policy.Scope"
          class="sales-inline-control"
          :class="policy.Mode === 'open' ? 'is-pausing' : 'is-restoring'"
        >
          <div class="sales-inline-label">
            <span>{{
              policy.Mode === 'open'
                ? 'Продажи открыты'
                : 'Продажи приостановлены'
            }}</span>
          </div>
          <button
            type="button"
            class="sales-inline-switch"
            role="switch"
            :aria-checked="policy.Mode === 'open'"
            :aria-label="
              policy.Mode === 'open'
                ? 'Приостановить продажи'
                : 'Восстановить продажи'
            "
            :disabled="salesBusy || loading || Boolean(error)"
            @click="changeSales(policy)"
          >
            <span class="sales-inline-track" aria-hidden="true"><span /></span>
          </button>
        </div>
      </template>
      <p v-else class="sales-control-unavailable" role="status">
        Управление продажами недоступно для этой сессии.
      </p>
      <p v-if="salesError" class="banner error" role="alert">
        {{ salesError }}
      </p>
      <p v-else-if="salesBusy" role="status">Сохраняем состояние продаж…</p>
      <button
        v-if="error"
        type="button"
        class="ad-button ad-secondary"
        :disabled="loading"
        @click="$emit('reload')"
      >
        Обновить состояние
      </button>
    </section>

    <section
      v-else-if="section === 'history'"
      class="section-content"
      aria-labelledby="history-title"
    >
      <h3 id="history-title">История инцидентов</h3>
      <p class="muted">
        Показаны последние записи, доступные в выборке. Полная история
        административных действий — в разделе «Журнал действий».
      </p>
      <div v-if="!incidents.length" class="empty">
        <strong>Нет записей об инцидентах в текущей выборке</strong>
      </div>
      <ol v-else class="incident-list">
        <li
          v-for="(item, index) in pageIncidents"
          :key="`${item.kind}-${index}`"
        >
          <time>{{ dateTime(item.date) }}</time>
          <div>
            <strong>{{ item.title }}</strong><small>{{
              reasonLabel(item.reason)
            }}</small>
            <details>
              <summary>Технические сведения</summary>
              <code>{{ item.details }}</code>
            </details>
          </div>
        </li>
      </ol>
      <p v-if="filteredIncidents.length > pageSize" class="pagination">
        <button
          class="ad-button ad-secondary"
          :disabled="page === 0"
          @click="page--"
        >
          Назад</button
        ><span
          >Страница {{ page + 1 }} из
          {{ Math.ceil(filteredIncidents.length / pageSize) }}</span
        ><button
          class="ad-button ad-secondary"
          :disabled="(page + 1) * pageSize >= filteredIncidents.length"
          @click="page++"
        >
          Дальше
        </button>
      </p>
    </section>

    <section
      v-else-if="section === 'maintenance'"
      class="section-content maintenance-section"
      aria-labelledby="maintenance-title"
    >
      <header class="maintenance-heading">
        <span class="maintenance-heading-icon" aria-hidden="true">
          <AdminIcon name="shield-check" :size="20" />
        </span>
        <div class="maintenance-heading-copy">
          <h3 id="maintenance-title">Расширенное обслуживание</h3>
        </div>
        <AdminTooltip label="Что такое расширенное обслуживание?">
          Команды владельца выполняют защищённые действия. Сверка и
          предварительный просмотр сами по себе не меняют права или финансовые
          записи.
        </AdminTooltip>
      </header>
      <R1OwnerOperationCommand
        ref="command"
        :data="data"
        :back-label="commandBackLabel"
        @back="returnFromCommand"
        @accepted="showCommandNotice"
        @reload="(owner) => $emit('reload', owner)"
      />
    </section>

    <section v-else class="section-content" aria-labelledby="setup-title">
      <h3 id="setup-title">Первоначальная настройка продаж</h3>
      <p class="muted">
        Одноразовые этапы запуска отделены от повседневной обработки инцидентов.
      </p>
      <R1LaunchSetup />
    </section>
  </section>
</template>

<script setup>
import { computed, ref, nextTick, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import api, { adminUsersApi } from '@/api'
import R1OwnerOperationCommand from './R1OwnerOperationCommand.vue'
import R1LaunchSetup from './R1LaunchSetup.vue'
import AdminIcon from './shared/AdminIcon.vue'
import AdminTooltip from './shared/AdminTooltip.vue'
import {
  initialOwnerOperationSection,
  isVisibleOwnerOperationSection,
} from './ownerOperationSections.mjs'
import {
  minorMoney,
  operationLabels,
  paymentNeedsAttention,
  refundNeedsAttention,
  vpnIsPending,
  vpnNeedsOwnerAttention,
  paymentProblemReason,
  refundProblemReason,
} from './ownerOperationsModel.mjs'
const props = defineProps({
  data: { type: Object, required: true },
  loading: Boolean,
  error: String,
  allowedSections: { type: Array, default: null },
  visibleSections: { type: Array, default: null },
  compact: Boolean,
  title: String,
  paymentSearchQuery: { type: String, default: undefined },
})
const emit = defineEmits(['reload'])
const route = useRoute(),
  router = useRouter(),
  validSections = [
    'overview',
    'issues',
    'payments',
    'vpn',
    'sales',
    'history',
    'maintenance',
    'setup',
  ]
const allowedSections = computed(() =>
  props.allowedSections?.length
    ? props.allowedSections.filter((id) => validSections.includes(id))
    : validSections,
)
const visibleSectionIds = computed(() => {
  const requested = props.visibleSections?.length
    ? props.visibleSections.filter((id) => allowedSections.value.includes(id))
    : allowedSections.value
  return requested.length ? requested : allowedSections.value
})
const section = ref(
    initialOwnerOperationSection(
      route.query.ops,
      allowedSections.value,
      visibleSectionIds.value,
    ),
  ),
  command = ref(null),
  commandReturnSection = ref(''),
  commandNotice = ref(null),
  selectedUser = ref(props.data.user_id || ''),
  userQuery = ref(''),
  userMatches = ref([]),
  userSearchError = ref(''),
  userSearchBusy = ref(false),
  searchTimer = ref(0),
  listQuery = ref(''),
  page = ref(0),
  pageSize = ref(10)
watch(allowedSections, (allowed) => {
  if (!allowed.includes(section.value)) section.value = allowed[0] || 'overview'
})
watch(
  () => route.query.ops,
  (value) => {
    if (
      isVisibleOwnerOperationSection(value, visibleSectionIds.value) &&
      value !== section.value
    )
      section.value = value
  },
)
watch(section, (value) => {
  if (route.query.ops !== value)
    router.push({ query: { ...route.query, ops: value } })
})
const pendingVPN = computed(() =>
  (props.data.projections || []).filter(vpnIsPending),
)
const actionableVPN = computed(() =>
  pendingVPN.value.filter(vpnNeedsOwnerAttention),
)
const automaticVPN = computed(() =>
  pendingVPN.value.filter((row) => !vpnNeedsOwnerAttention(row)),
)
const pendingPayments = computed(() =>
  (props.data.orders || []).filter(paymentNeedsAttention),
)
const pendingRefunds = computed(() =>
  (props.data.refunds || []).filter(refundNeedsAttention),
)
const paymentListQuery = computed(() =>
  props.paymentSearchQuery === undefined
    ? listQuery.value
    : props.paymentSearchQuery.trim(),
)
const filteredPayments = computed(() =>
  pendingPayments.value.filter(
    (row) =>
      !paymentListQuery.value ||
      `${orderKind(row.kind)} ${orderState(row.state)} ${row.id} ${row.user_id} ${row.attempt_id || ''} ${row.amount_minor} ${row.created_at} ${paymentProblemReason(row)}`
        .toLowerCase()
        .includes(paymentListQuery.value.toLowerCase()),
  ),
)
const pagePayments = computed(() =>
  filteredPayments.value.slice(
    page.value * pageSize.value,
    (page.value + 1) * pageSize.value,
  ),
)
const filteredRefunds = computed(() =>
  pendingRefunds.value.filter(
    (row) =>
      !paymentListQuery.value ||
      `Возврат ${refundState(row.state)} ${row.id} ${row.order_id} ${row.user_id} ${row.amount_minor} ${row.created_at} ${refundProblemReason(row)}`
        .toLowerCase()
        .includes(paymentListQuery.value.toLowerCase()),
  ),
)
const filteredPaymentEntries = computed(() => {
  const entries = [
    ...filteredPayments.value.map((row) => ({
      key: `order-${row.id}`,
      kind: 'order',
      row,
      title: orderKind(row.kind),
      status: orderState(row.state),
      reason: paymentProblemReason(row),
      date: row.created_at,
    })),
    ...filteredRefunds.value.map((row) => ({
      key: `refund-${row.id}`,
      kind: 'refund',
      row,
      title: 'Возврат',
      status: refundState(row.state),
      reason: refundProblemReason(row),
      date: row.created_at,
    })),
  ]
  return entries.sort(
    (a, b) => Date.parse(b.date || '') - Date.parse(a.date || ''),
  )
})
const pagePaymentEntries = computed(() =>
  filteredPaymentEntries.value.slice(
    page.value * pageSize.value,
    (page.value + 1) * pageSize.value,
  ),
)
const salesPolicies = computed(() =>
  (props.data.sales || []).filter((policy) => policy.Scope === 'all'),
)
const pageRefunds = computed(() =>
  filteredRefunds.value.slice(
    page.value * pageSize.value,
    (page.value + 1) * pageSize.value,
  ),
)
const visibleVPN = computed(() =>
  section.value === 'vpn' ? pendingVPN.value : actionableVPN.value,
)
const filteredVPN = computed(() =>
  visibleVPN.value.filter(
    (row) =>
      !listQuery.value ||
      `${modeLabel(row.mode)} ${phaseLabel(row.phase)} ${row.identity_id} ${row.user_id} ${row.attempt_id || ''} ${row.last_safe_error || ''}`
        .toLowerCase()
        .includes(listQuery.value.toLowerCase()),
  ),
)
const pageVPN = computed(() =>
  filteredVPN.value.slice(
    page.value * pageSize.value,
    (page.value + 1) * pageSize.value,
  ),
)
const filteredIncidents = computed(() =>
  incidents.value.filter(
    (row) =>
      !listQuery.value ||
      `${row.title} ${reasonLabel(row.reason)} ${row.date} ${row.details}`
        .toLowerCase()
        .includes(listQuery.value.toLowerCase()),
  ),
)
const pageIncidents = computed(() =>
  filteredIncidents.value.slice(
    page.value * pageSize.value,
    (page.value + 1) * pageSize.value,
  ),
)
const filteredRevokes = computed(() =>
  (props.data.revokes || []).filter(
    (row) =>
      !listQuery.value ||
      `${row.command_id} ${row.user_id} ${row.requested_at}`
        .toLowerCase()
        .includes(listQuery.value.toLowerCase()),
  ),
)
const pageRevokes = computed(() =>
  filteredRevokes.value.slice(
    page.value * pageSize.value,
    (page.value + 1) * pageSize.value,
  ),
)
watch([listQuery, pageSize, section, () => props.data], () => {
  page.value = 0
})
const attentionCount = computed(
  () =>
    actionableVPN.value.length +
    pendingPayments.value.length +
    pendingRefunds.value.length,
)
const sections = computed(() =>
  [
    { id: 'overview', label: 'Обзор' },
    { id: 'issues', label: 'Текущие проблемы', count: attentionCount.value },
    { id: 'payments', label: 'Платежи' },
    { id: 'vpn', label: 'VPN-активации', count: pendingVPN.value.length },
    { id: 'sales', label: 'Продажи' },
    { id: 'history', label: 'История' },
    { id: 'maintenance', label: 'Обслуживание' },
    { id: 'setup', label: 'Первый запуск' },
  ].filter((item) => visibleSectionIds.value.includes(item.id)),
)
const sectionReturnLabels = {
  payments: 'К списку платежей',
  issues: 'К списку задач',
  vpn: 'К списку VPN-операций',
  sales: 'К продажам',
  history: 'К истории',
}
const commandBackTarget = computed(() => {
  const visible = props.visibleSections?.length
    ? props.visibleSections.filter((id) => allowedSections.value.includes(id))
    : allowedSections.value
  if (
    commandReturnSection.value &&
    visible.includes(commandReturnSection.value)
  )
    return commandReturnSection.value
  return visible.includes('payments')
    ? 'payments'
    : visible.includes('issues')
      ? 'issues'
      : visible[0] || 'overview'
})
const commandBackLabel = computed(
  () => sectionReturnLabels[commandBackTarget.value] || 'К списку',
)
function returnFromCommand() {
  section.value = commandBackTarget.value
  nextTick(() => window.scrollTo({ top: 0, behavior: 'smooth' }))
}
function showCommandNotice(result) {
  const action = operationLabels[result.action] || 'Операция'
  if (result.preview) {
    commandNotice.value = {
      preview: true,
      pending: false,
      title: `${action}: выполнено в превью`,
      message:
        'Команда только имитирована. Данные не изменились; задача остаётся в списке.',
    }
    return
  }
  const completedStates = new Set([
    'resolved',
    'linked_no_url',
    'refund_recorded',
    'policy_committed',
  ])
  const pending =
    result.state === 'requested' || !completedStates.has(result.state)
  commandNotice.value = {
    preview: false,
    pending,
    title: pending
      ? `${action}: команда принята`
      : `${action}: обработано по ответу API`,
    message: pending
      ? 'Запись останется в списке, пока API не покажет, что больше не требует внимания.'
      : 'Список обновлён. Если запись ещё требует действия, она останется в очереди.',
  }
}
const incidents = computed(() =>
  [
    ...(props.data.inbound_events || []).map((item) => ({
      kind: 'membership',
      date: item.occurred_at,
      title: inboundTitle(item.state),
      reason: item.reason,
      details: `Policy ${item.policy_hash || 'не указан'} · ${item.reason || ''}`,
    })),
    ...(props.data.revokes || []).map((item) => ({
      kind: 'revoke',
      date: item.requested_at,
      title: 'Запрошен отзыв VPN-конфигурации',
      reason: 'credential_revoke_requested',
      details: `Команда ${item.command_id} · пользователь ${item.user_id}`,
    })),
  ].sort((a, b) => new Date(b.date) - new Date(a.date)),
)
const money = minorMoney
function scopeLabel(value) {
  return (
    {
      all: 'Все продукты',
      ordinary_period: 'Подписки',
      device_extension: 'Дополнительные устройства',
      bypass_pack: 'Обходной трафик',
    }[value] || 'Другой продукт'
  )
}
function modeLabel(value) {
  return value === 'bypass'
    ? 'Bypass'
    : value === 'ordinary'
      ? 'Основная подписка'
      : 'VPN-доступ'
}
function phaseLabel(value) {
  return (
    {
      unknown: 'Требует сверки',
      inflight: 'Выполняется',
      pending: 'Ожидает доставки',
      failed: 'Не завершена',
    }[value] || 'Обновляется'
  )
}
function operationTitle(row) {
  return row.mode === 'bypass'
    ? 'Обновление Bypass'
    : row.mode === 'ordinary'
      ? 'Обновление основной подписки'
      : 'Обновление VPN-доступа'
}
function operationReason(row) {
  if (
    row.check_status === 'state_conflict' ||
    row.last_safe_error === 'native_panel_state_conflict'
  )
    return 'Panel показывает значения, отличающиеся от сохранённых и запрошенных.'
  if (
    String(row.last_safe_error || '').startsWith('panel_read_') ||
    String(row.last_safe_error || '').startsWith('reconcile_panel_read_') ||
    row.check_status === 'panel_unavailable'
  )
    return 'Не удалось прочитать состояние Panel; автоматическая проверка повторится.'
  if (
    row.last_safe_error === 'native_panel_preflight_failed' ||
    row.last_safe_error === 'native_panel_preflight_not_dispatched'
  )
    return 'Не удалось прочитать состояние Panel до изменения; запрос на изменение не отправлялся.'
  if (row.last_safe_error === 'native_panel_stock_observation_disabled')
    return 'Политика безопасности не разрешает закрыть операцию одним чтением Panel; требуется штатное решение владельца.'
  if (
    row.last_safe_error === 'native_target_not_observed' ||
    row.check_status === 'previous_state_confirmed'
  )
    return 'Panel стабильно показывает прежние настройки; в очередь поставлено применение актуальных настроек Fusion.'
  if (row.last_safe_error === 'native_observation_failed')
    return 'Panel не подтвердила изменение; система проверяет, что фактически применено.'
  if (row.last_safe_error === 'native_patch_unknown')
    return 'Ответ на изменение не получен; система сверяет текущее состояние без повторной отправки старого запроса.'
  return 'Изменение ещё не подтверждено в Panel.'
}
function nativeSummary(value) {
  if (!value) return 'не зафиксировано'
  const parts = []
  if (value.enabled === false || value.status === 'DISABLED') {
    parts.push('доступ выключен')
  } else if (value.enabled === true || value.status === 'ACTIVE') {
    parts.push('доступ включён')
  }
  if (value.devices != null)
    parts.push(
      `${value.devices} ${plural(value.devices, 'устройство', 'устройства', 'устройств')}`,
    )
  if (value.expiry)
    parts.push(`до ${new Date(value.expiry).toLocaleDateString('ru-RU')}`)
  if (value.traffic_limit_bytes != null)
    parts.push(
      `${(Number(value.traffic_limit_bytes) / 1024 ** 3).toLocaleString('ru-RU', { maximumFractionDigits: 1 })} ГБ`,
    )
  if (value.traffic_strategy)
    parts.push(
      value.traffic_strategy === 'NO_RESET'
        ? 'без сброса трафика'
        : 'сброс трафика по расписанию',
    )
  if (value.squad_count != null && value.squad_count > 0)
    parts.push(
      `${value.squad_count} ${plural(value.squad_count, 'группа', 'группы', 'групп')}`,
    )
  return parts.length ? parts.join(' · ') : 'параметры не получены'
}
function plural(n, one, few, many) {
  const x = Math.abs(Number(n)) % 100,
    y = x % 10
  return x > 10 && x < 20 ? many : y > 1 && y < 5 ? few : y === 1 ? one : many
}
function operationValues(row) {
  return `Было: ${nativeSummary(row.before)} · Запрошено: ${nativeSummary(row.requested)} · Сейчас в Panel: ${row.current ? nativeSummary(row.current) : 'неизвестно'}`
}
function automaticStatus(row) {
  if (
    row.check_status === 'state_conflict' ||
    row.last_safe_error === 'native_panel_state_conflict'
  )
    return 'Обнаружено расхождение · требуется решение владельца'
  if (
    String(row.last_safe_error || '').startsWith('panel_read_') ||
    String(row.last_safe_error || '').startsWith('reconcile_panel_read_') ||
    row.check_status === 'panel_unavailable'
  )
    return `Panel недоступна · повтор ${row.next_check_at ? dateTime(row.next_check_at) : 'запланирован автоматически'}${row.last_check_at ? ` · проверено ${dateTime(row.last_check_at)}` : ''}`
  if (
    row.check_status === 'previous_state_confirmed' ||
    row.last_safe_error === 'native_target_not_observed'
  )
    return `Прежнее состояние проверено${row.last_check_at ? ` · ${dateTime(row.last_check_at)}` : ''} · актуальные настройки применятся автоматически${row.next_check_at ? ` · ${dateTime(row.next_check_at)}` : ''}`
  if (row.last_check_at && row.check_status === 'matched')
    return `Panel подтверждает целевые настройки · ${dateTime(row.last_check_at)}`
  return `Автоматическая проверка ожидает повтора${row.next_check_at ? ` · ${dateTime(row.next_check_at)}` : ''}${row.last_check_at ? ` · последняя проверка ${dateTime(row.last_check_at)}` : ''}`
}
function orderKind(value) {
  return (
    {
      period: 'Подписка',
      device_extension: 'Дополнительное устройство',
      bypass_pack: 'Bypass',
    }[value] || 'Покупка'
  )
}
function orderState(value) {
  return (
    {
      pending: 'Ожидает оплаты',
      unknown: 'Платёж требует сверки',
      paid: 'Оплачен · ожидает выдачи',
      access_pending: 'Выдача проверяется',
      purchased_scheduled: 'Запланирован',
      fulfilled: 'Выдан',
      failed: 'Не завершён',
      cancelled: 'Отменён',
      refunded: 'Возвращён',
    }[value] || 'Состояние требует проверки'
  )
}
function refundState(value) {
  return (
    {
      requested: 'Ожидает подтверждения',
      unknown: 'Требует сверки',
      failed: 'Не подтверждён',
    }[String(value).toLowerCase()] || 'Состояние требует проверки'
  )
}
function inboundTitle(value) {
  return (
    {
      unknown: 'Проверка групп: результат неизвестен',
      drift: 'Проверка групп: обнаружено расхождение',
      observed: 'Проверка групп выполнена',
      matched: 'Состав групп совпадает',
      mismatch: 'Состав групп отличается',
      failed: 'Проверка групп не выполнена',
    }[value] || 'Проверка состава групп'
  )
}
function providerStatus(value) {
  return (
    {
      confirmed: 'подтверждён',
      pending: 'ожидает',
      failed: 'ошибка',
      unknown: 'неизвестен',
      created: 'создан',
    }[value] ||
    value ||
    'не получен'
  )
}
function reasonLabel(value) {
  const labels = {
    direct_panel_request_failed: 'Не удалось проверить состояние Panel',
    native_panel_preflight_failed:
      'Сбой предварительного чтения Panel; старый код подтверждает, что PATCH не вызывался',
    native_panel_preflight_not_dispatched:
      'Не удалось прочитать Panel до PATCH; PATCH не отправлялся',
    native_panel_patch_not_dispatched:
      'Предварительное чтение Panel не завершилось; PATCH не отправлялся',
    native_panel_preflight_retries_exhausted:
      'Panel не ответила после пяти попыток; повтор запланирован через 24 часа',
    panel_read_timeout:
      'Предварительное чтение Panel: превышено время ожидания',
    panel_read_connection: 'Предварительное чтение Panel: ошибка соединения',
    panel_read_invalid_response:
      'Предварительное чтение Panel: некорректный ответ',
    panel_read_identity_mismatch:
      'Предварительное чтение Panel: данные не совпали с привязкой аккаунта',
    panel_read_authorization_config:
      'Предварительное чтение Panel: ошибка авторизации клиента',
    panel_read_other: 'Предварительное чтение Panel: другая ошибка',
    native_target_invalid: 'Целевые параметры подключения недопустимы',
    native_patch_unknown:
      'Изменение могло быть отправлено; требуется безопасная сверка Panel',
    native_observation_failed:
      'Не удалось подтвердить результат чтением из Panel',
    native_hwid_registry: 'Не удалось прочитать список устройств',
    native_hwid_read_failed: 'Не удалось сверить список устройств в Panel',
    native_hwid_delete_unknown: 'Результат удаления устройства требует сверки',
    observed_membership: 'Проверка состава групп',
    restore_closed: 'Блокировка после восстановления',
    t092_panel_observation: 'Сверка Panel по T-092',
    owner_pause: 'Приостановка владельцем',
    owner_resume: 'Возобновление продаж владельцем',
  }
  if (labels[value]) return labels[value]
  const http = /^panel_read_http_(\d{3})$/.exec(value || '')
  if (http) return `Предварительное чтение Panel: HTTP ${http[1]}`
  const auth = /^panel_read_authorization_(\d{3})$/.exec(value || '')
  if (auth)
    return `Предварительное чтение Panel: отказ авторизации, HTTP ${auth[1]}`
  return value ? 'Требуется сверка операции' : 'Причина не указана'
}
function shortID(value) {
  return value ? String(value).slice(0, 8) : 'не указан'
}
function dateTime(value) {
  const d = new Date(value)
  return Number.isNaN(d.getTime())
    ? 'Дата неизвестна'
    : d.toLocaleString('ru-RU')
}
function userTitle(user) {
  return user.username
    ? `@${user.username}`
    : user.email ||
        (user.telegram_id
          ? `Telegram ${user.telegram_id}`
          : `Пользователь ${shortID(user.id)}`)
}
function userSecondary(user) {
  return [
    user.email || '',
    user.telegram_id ? `Telegram ${user.telegram_id}` : '',
    `ID ${user.id}`,
  ]
    .filter(Boolean)
    .join(' · ')
}
async function searchUsers() {
  clearTimeout(searchTimer.value)
  if (!userQuery.value.trim()) {
    userMatches.value = []
    userSearchError.value = ''
    return
  }
  searchTimer.value = setTimeout(async () => {
    userSearchBusy.value = true
    userSearchError.value = ''
    try {
      const { data } = await adminUsersApi.getUsers({
        q: userQuery.value.trim(),
        page: 1,
        limit: 10,
        status: 'all',
      })
      userMatches.value = Array.isArray(data?.data) ? data.data : []
      if (!userMatches.value.length)
        userSearchError.value = 'Пользователи не найдены'
    } catch (e) {
      userSearchError.value = e.message || 'Не удалось выполнить поиск'
    } finally {
      userSearchBusy.value = false
    }
  }, 180)
}
function selectUser(user) {
  selectedUser.value = user.id
  userMatches.value = []
  emit('reload', user.id)
}
function clearUser() {
  selectedUser.value = ''
  userQuery.value = ''
  userMatches.value = []
  emit('reload', '')
}
async function openMaintenance(action, row) {
  commandReturnSection.value = section.value
  section.value = 'maintenance'
  await nextTick()
  command.value?.prepareContextAction?.(action, row)
}
async function prepareNativeResolution(row) {
  commandReturnSection.value = section.value
  section.value = 'maintenance'
  await nextTick()
  if (
    !command.value?.prepareNativeResolution?.({
      ...row,
      operation_title: operationTitle(row),
      operation_values: operationValues(row),
    })
  )
    return
}
async function preparePaymentReview(row) {
  commandReturnSection.value = section.value
  section.value = 'maintenance'
  await nextTick()
  command.value?.preparePaymentReview?.(row)
}
async function preparePaidRetry(row) {
  commandReturnSection.value = section.value
  section.value = 'maintenance'
  await nextTick()
  command.value?.prepareContextAction?.('retry_paid', row)
}
async function prepareRefundConfirmation(row) {
  commandReturnSection.value = section.value
  section.value = 'maintenance'
  await nextTick()
  command.value?.prepareRefundConfirmation?.(row)
}
async function prepareRevokeAction(row) {
  commandReturnSection.value = section.value
  section.value = 'maintenance'
  await nextTick()
  command.value?.prepareRevokeAction?.(row)
}
const salesBusy = ref(false)
const salesError = ref('')

async function changeSales(policy) {
  if (salesBusy.value || props.loading || props.error) return
  const pause = policy.Mode === 'open'
  if (
    !window.confirm(
      pause
        ? 'Приостановить новые покупки? Действующие подписки продолжат работать.'
        : 'Открыть продажи для новых покупок?',
    )
  )
    return

  salesBusy.value = true
  salesError.value = ''
  try {
    await api.post('/admin/operations', {
      command_id: crypto.randomUUID(),
      action: 'sales_change',
      scope: policy.Scope,
      mode: pause ? 'paused' : 'open',
      revision: String(policy.Revision),
      reason: pause ? 'owner_pause' : 'owner_resume',
    })
  } catch (e) {
    salesError.value = e.status
      ? e.message
      : 'Ответ на изменение не получен. Проверьте обновлённое состояние продаж.'
  } finally {
    emit('reload')
    salesBusy.value = false
  }
}
</script>

<style scoped>
.ops {
  display: grid;
  gap: 16px;
}
.command-notice {
  display: flex;
  align-items: flex-start;
  gap: 11px;
  padding: 13px 14px;
  border: 1px solid var(--admin-kit-line);
  border-radius: var(--admin-kit-radius-md);
  background: var(--admin-kit-raised);
}
.command-notice > :deep(svg) {
  flex: none;
  margin-top: 1px;
  color: var(--admin-kit-accent);
}
.command-notice > div {
  min-width: 0;
  flex: 1;
}
.command-notice strong {
  display: block;
  margin-bottom: 3px;
  color: var(--admin-kit-text);
  font-size: 13px;
}
.command-notice p {
  margin: 0;
  color: var(--admin-kit-muted);
  font-size: 13px;
  line-height: 1.45;
}
.command-notice button {
  display: grid;
  place-items: center;
  width: 36px;
  height: 36px;
  flex: none;
  border: 0;
  border-radius: 9px;
  background: transparent;
  color: var(--admin-kit-muted);
  font-size: 22px;
  cursor: pointer;
}
.ops-top {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 14px;
}
.ops-top h2 {
  margin: 0;
  font-size: 20px;
}
.ops-top p,
.muted,
.hint {
  margin: 6px 0;
  color: var(--ad-muted);
  font-size: 13px;
}
.summary {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  border: 1px solid var(--ad-line);
  border-radius: 12px;
  overflow: hidden;
}
.summary > div {
  display: grid;
  gap: 5px;
  padding: 14px;
  border-right: 1px solid var(--ad-line);
}
.summary > div:last-child {
  border: 0;
}
.summary span {
  color: var(--ad-muted);
  font-size: 12px;
}
.summary strong {
  font-size: 18px;
}
.summary-unknown strong {
  font-size: 14px;
}
.user-filter {
  display: grid;
  gap: 8px;
  padding: 13px 0;
  border-bottom: 1px solid var(--ad-line);
}
.user-filter label {
  display: grid;
  gap: 7px;
  font-size: 13px;
}
.lookup {
  display: flex;
  gap: 8px;
}
.lookup input {
  width: 100%;
  min-width: 0;
  min-height: 42px;
  padding: 9px 11px;
  border: 1px solid var(--ad-line);
  border-radius: 10px;
  background: var(--ad-surface);
  color: inherit;
}
.user-results {
  margin: 0;
  padding: 0;
  list-style: none;
  border: 1px solid var(--ad-line);
  border-radius: 10px;
}
.user-results li {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 10px;
  padding: 10px;
  border-bottom: 1px solid var(--ad-line);
}
.user-results li:last-child {
  border-bottom: 0;
}
.user-results small,
.compact-list small {
  display: block;
  margin-top: 4px;
  color: var(--ad-muted);
  overflow-wrap: anywhere;
}
.selected-user {
  margin: 0;
  color: var(--ad-muted);
  font-size: 12px;
}
.link-button {
  border: 0;
  background: none;
  color: var(--ad-accent);
  text-decoration: underline;
}
.section-nav {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  padding: 2px 0 8px;
}
.section-nav button {
  display: flex;
  align-items: center;
  gap: 7px;
  min-height: 40px;
  padding: 8px 12px;
  border: 1px solid var(--ad-line);
  border-radius: 9px;
  background: transparent;
  color: inherit;
}
.section-nav button[aria-current='page'] {
  background: var(--ad-accent-soft, #24364a);
  border-color: var(--ad-accent);
  font-weight: 600;
}
.section-nav span {
  min-width: 20px;
  padding: 1px 5px;
  border-radius: 99px;
  background: #ffffff12;
  text-align: center;
  font-size: 11px;
}
.mobile-nav {
  display: none;
}
.section-content {
  display: grid;
  gap: 10px;
  min-width: 0;
}
.section-content h3 {
  margin: 3px 0;
  font-size: 18px;
}
.section-content h4 {
  margin: 16px 0 2px;
  font-size: 14px;
}
.payment-section-title {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  min-width: 0;
  font-size: 18px;
  font-weight: 600;
  line-height: 1.3;
  letter-spacing: -0.015em;
}
.payment-section-title > span {
  flex: 1 1 auto;
  min-width: 0;
}
.payment-section-title > :deep(.ad-tooltip-anchor) {
  flex: none;
  margin-top: 2px;
}
.payment-operations-section {
  padding: 18px;
  border: 1px solid var(--admin-kit-line);
  border-radius: var(--admin-kit-radius-xl);
  background: var(--admin-kit-card);
  box-shadow: var(--admin-kit-shadow);
}
.payment-table-wrap {
  width: 100%;
  min-width: 0;
  overflow-x: auto;
  border: 1px solid var(--admin-kit-line);
  border-radius: var(--admin-kit-radius-lg);
  background: var(--admin-kit-card);
  -webkit-overflow-scrolling: touch;
}
.payment-table-controls {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  color: var(--admin-kit-muted);
  font-size: 12px;
}
.payment-table-controls label {
  display: flex;
  align-items: center;
  gap: 8px;
}
.payment-table-controls select {
  min-width: 76px;
  min-height: 40px;
  padding: 0 28px 0 10px;
  border: 1px solid var(--admin-kit-line);
  border-radius: 10px;
  background: var(--admin-kit-raised);
  color: var(--admin-kit-text);
  font: inherit;
}
.payment-table {
  width: 100%;
  border-collapse: collapse;
  text-align: left;
  font-size: 13px;
}
.payment-table th,
.payment-table td {
  padding: 13px 12px;
  border-bottom: 1px solid var(--admin-kit-line);
  vertical-align: top;
}
.payment-table th {
  color: var(--admin-kit-muted);
  font-size: 11px;
  font-weight: 650;
  letter-spacing: 0.035em;
  text-transform: uppercase;
  white-space: nowrap;
}
.payment-table tbody tr:last-child td {
  border-bottom: 0;
}
.payment-table td:first-child {
  min-width: 185px;
}
.payment-table td > strong {
  display: block;
}
.payment-table td > small {
  display: block;
  margin-top: 4px;
  color: var(--admin-kit-muted);
  overflow-wrap: anywhere;
}
.payment-table td details {
  margin-top: 7px;
  color: var(--admin-kit-muted);
}
.payment-table td details summary {
  min-height: 38px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  cursor: pointer;
  list-style: none;
}
.payment-table td details summary::-webkit-details-marker {
  display: none;
}
.payment-table td details summary::marker {
  content: '';
}
.payment-table .payment-tech summary {
  color: var(--admin-kit-text);
}
.payment-tech summary :deep(svg) {
  flex: none;
  color: var(--admin-kit-muted);
  transition: transform 160ms ease;
}
.payment-tech[open] summary :deep(svg) {
  transform: rotate(180deg);
}
.payment-tech dl {
  display: grid;
  gap: 0;
  margin: 4px 0 0;
  padding-top: 4px;
  border-top: 1px solid var(--admin-kit-line);
}
.payment-tech dl > div {
  display: grid;
  grid-template-columns: minmax(100px, 0.38fr) minmax(0, 1fr);
  gap: 10px;
  padding: 8px 0;
  border-bottom: 1px solid
    color-mix(in srgb, var(--admin-kit-line) 70%, transparent);
}
.payment-tech dl > div:last-child {
  border-bottom: 0;
}
.payment-tech dt {
  color: var(--admin-kit-muted);
  font-size: 12px;
}
.payment-tech dd {
  min-width: 0;
  margin: 0;
  color: var(--admin-kit-text);
  font-size: 12px;
  overflow-wrap: anywhere;
}
.payment-table td code {
  display: inline;
  max-width: 100%;
  color: var(--admin-kit-text);
  font-family: var(--admin-kit-mono, ui-monospace, monospace);
  font-size: 11px;
  white-space: normal;
  overflow-wrap: anywhere;
}
.payment-status {
  display: inline-flex;
  padding: 4px 8px;
  border: 1px solid var(--admin-kit-line);
  border-radius: 999px;
  background: var(--admin-kit-raised);
  line-height: 1.25;
}
.payment-amount {
  white-space: nowrap;
  font-weight: 650;
}
.payment-action {
  min-width: 170px;
}
.payment-action .ad-button {
  min-height: 40px;
  white-space: normal;
}
.sr-only {
  position: absolute;
  width: 1px;
  height: 1px;
  padding: 0;
  margin: -1px;
  overflow: hidden;
  clip: rect(0, 0, 0, 0);
  white-space: nowrap;
  border: 0;
}
.maintenance-section {
  gap: 18px;
  padding: 20px;
  border: 1px solid var(--admin-kit-line);
  border-radius: var(--admin-kit-radius-xl);
  background: var(--admin-kit-card);
  box-shadow: var(--admin-kit-shadow);
}
.maintenance-heading {
  display: flex;
  align-items: center;
  gap: 13px;
}
.maintenance-heading-copy {
  flex: 1;
  min-width: 0;
}
.maintenance-heading-icon {
  display: grid;
  place-items: center;
  width: 40px;
  height: 40px;
  flex: none;
  border: 1px solid var(--admin-kit-line);
  border-radius: 12px;
  background: var(--admin-kit-raised);
  color: var(--admin-kit-accent);
  font-size: 20px;
  font-weight: 650;
}
.maintenance-heading h3 {
  margin: 0 0 4px;
  font-size: 18px;
  font-weight: 600;
  line-height: 1.3;
  letter-spacing: -0.015em;
}
.maintenance-heading p {
  margin: 0;
}
.empty {
  display: grid;
  gap: 4px;
  padding: 20px 14px;
  border: 1px dashed var(--ad-line);
  border-radius: 10px;
}
.empty span {
  color: var(--ad-muted);
  font-size: 13px;
}
.auto-queue-note {
  margin: 0;
  padding: 9px 12px;
  border-left: 2px solid var(--ad-line);
  color: var(--ad-muted);
  font-size: 13px;
}
.small-empty {
  padding: 10px 12px;
  color: var(--ad-muted);
}
.compact-list,
.incident-list {
  margin: 0;
  padding: 0;
  list-style: none;
}
.compact-list > li {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 12px;
  padding: 12px 0;
  border-bottom: 1px solid var(--ad-line);
}
.compact-list > li > span {
  flex: 1;
  min-width: min(100%, 240px);
}
.compact-list details {
  flex-basis: 100%;
  font-size: 12px;
  color: var(--ad-muted);
}
.compact-list details summary {
  cursor: pointer;
}
.compact-list code {
  display: block;
  margin-top: 6px;
  overflow-wrap: anywhere;
  font-size: 11px;
}
.sales-section {
  gap: 0;
}
.sales-inline-control {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  min-height: 44px;
}
.sales-inline-label {
  display: flex;
  align-items: center;
  gap: 5px;
  min-width: 0;
  font-size: 14px;
  font-weight: 600;
}
.sales-inline-control.is-pausing .sales-inline-label {
  color: #e5c46b;
}
.sales-inline-control.is-restoring .sales-inline-label {
  color: #a8d4b7;
}
.sales-inline-switch {
  display: grid;
  place-items: center;
  width: 48px;
  height: 42px;
  flex: none;
  padding: 0;
  border: 0;
  border-radius: 10px;
  background: transparent;
  cursor: pointer;
  -webkit-tap-highlight-color: transparent;
}
.sales-inline-switch:focus-visible {
  outline: 2px solid var(--admin-kit-accent);
  outline-offset: 2px;
}
.sales-inline-track {
  position: relative;
  width: 42px;
  height: 25px;
  border: 1px solid rgba(255, 255, 255, 0.14);
  border-radius: 99px;
  background: #34353d;
  transition:
    background-color 160ms ease,
    border-color 160ms ease;
}
.sales-inline-track > span {
  position: absolute;
  top: 3px;
  left: 3px;
  width: 17px;
  height: 17px;
  border-radius: 50%;
  background: #d0d0d8;
  transition:
    transform 160ms ease,
    background-color 160ms ease;
}
.sales-inline-control.is-pausing .sales-inline-track {
  border-color: rgba(229, 196, 107, 0.52);
  background: rgba(229, 196, 107, 0.2);
}
.sales-inline-control.is-restoring .sales-inline-track {
  border-color: rgba(132, 194, 164, 0.5);
  background: rgba(83, 145, 112, 0.28);
}
.sales-inline-control.is-restoring .sales-inline-track > span {
  transform: translateX(17px);
  background: #b9e3c7;
}
.sales-control-unavailable {
  margin: 0;
  color: var(--admin-kit-muted);
  font-size: 13px;
}
.incident-list li {
  display: grid;
  grid-template-columns: 160px 1fr;
  gap: 12px;
  padding: 12px 0;
  border-bottom: 1px solid var(--ad-line);
}
.incident-list time {
  font-size: 12px;
  color: var(--ad-muted);
}
.incident-list small {
  display: block;
  margin-top: 4px;
  color: var(--ad-muted);
}
.incident-list details {
  margin-top: 6px;
}
.incident-list code {
  overflow-wrap: anywhere;
  font-size: 11px;
}
.banner.error {
  padding: 10px;
  border: 1px solid #b55;
  border-radius: 8px;
}
.hint {
  padding: 10px;
  border-left: 3px solid var(--ad-accent);
}
.list-tools {
  display: flex;
  gap: 12px;
  align-items: end;
}
.list-tools label {
  display: grid;
  gap: 5px;
  min-width: 0;
  font-size: 12px;
  color: var(--ad-muted);
}
.list-tools label:first-child {
  flex: 1;
}
.list-tools input,
.list-tools select {
  min-height: 40px;
  padding: 8px 10px;
  border: 1px solid var(--ad-line);
  border-radius: 8px;
  background: var(--ad-surface);
  color: inherit;
}
.pagination {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 12px;
  margin: 4px 0;
  color: var(--ad-muted);
  font-size: 12px;
}
.pagination button {
  min-height: 40px;
}
.vpn-operation .vpn-copy {
  flex: 1;
  min-width: min(100%, 240px);
}
.vpn-operation .vpn-copy > strong {
  display: block;
}
.vpn-operation .auto-status {
  color: var(--ad-accent, #91bdf2);
}
.vpn-operation details {
  flex-basis: 100%;
  font-size: 12px;
  color: var(--ad-muted);
}
.vpn-operation details summary {
  cursor: pointer;
}
.vpn-operation code {
  display: block;
  overflow-wrap: anywhere;
}
.vpn-operation button {
  min-height: 42px;
}
@media (max-width: 760px) {
  .payment-operations-section {
    padding: 15px;
  }
  .summary {
    grid-template-columns: 1fr 1fr;
  }
  .summary > div:nth-child(2) {
    border-right: 0;
  }
  .summary > div:nth-child(-n + 2) {
    border-bottom: 1px solid var(--ad-line);
  }
  .ops-top {
    align-items: flex-start;
  }
  .ops-top .ad-button {
    min-height: 42px;
  }
  .section-nav {
    display: none;
  }
  .mobile-nav {
    display: grid;
    gap: 6px;
    font-size: 13px;
  }
  .mobile-nav select {
    width: 100%;
    min-height: 44px;
    padding: 9px 12px;
    border: 1px solid var(--ad-line);
    border-radius: 9px;
    background: var(--ad-surface);
    color: inherit;
  }
  .incident-list li {
    grid-template-columns: 1fr;
    gap: 5px;
  }
  .payment-table-wrap {
    overflow: visible;
    border: 0;
    background: transparent;
  }
  .payment-table,
  .payment-table tbody {
    display: block;
    width: 100%;
  }
  .payment-table thead {
    display: none;
  }
  .payment-table tbody {
    display: grid;
    gap: 10px;
  }
  .payment-table tbody tr {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
    gap: 0 12px;
    overflow: hidden;
    border: 1px solid var(--admin-kit-line);
    border-radius: var(--admin-kit-radius-lg);
    background: var(--admin-kit-card);
  }
  .payment-table td,
  .payment-table td:first-child {
    display: grid;
    align-content: start;
    gap: 4px;
    min-width: 0;
    padding: 11px 12px;
    border: 0;
    overflow-wrap: anywhere;
  }
  .payment-table td::before {
    content: attr(data-label);
    color: var(--admin-kit-muted);
    font-size: 11px;
    font-weight: 600;
  }
  .payment-table td.payment-operation::before {
    display: none;
  }
  .payment-table td:first-child,
  .payment-table td:last-child {
    grid-column: 1 / -1;
  }
  .payment-table td:first-child {
    padding-bottom: 8px;
  }
  .payment-table td:last-child {
    padding-top: 4px;
  }
  .payment-table td:last-child::before {
    display: none;
  }
  .payment-table td.payment-action .ad-button {
    width: 100%;
  }
  .payment-table td details {
    margin-top: 3px;
  }
}
@media (max-width: 430px) {
  .summary strong {
    font-size: 16px;
  }
  .summary > div {
    padding: 10px;
  }
  .summary-unknown strong {
    font-size: 12px;
  }
  .lookup {
    align-items: stretch;
  }
  .lookup .ad-button {
    min-width: 74px;
    padding-inline: 10px;
  }
  .compact-list > li {
    align-items: flex-start;
  }
  .compact-list button {
    width: 100%;
    min-height: 42px;
  }
  .user-results li {
    align-items: flex-start;
    flex-direction: column;
  }
  .user-results .ad-button {
    width: 100%;
    min-height: 42px;
  }
  .list-tools {
    align-items: stretch;
    flex-direction: column;
  }
  .pagination {
    justify-content: space-between;
    gap: 5px;
  }
}
</style>
