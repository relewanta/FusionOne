<template>
  <div class="admin-kit">
    <div class="kit-app">
      <aside class="kit-sidebar" aria-label="Боковое меню">
        <a class="kit-brand" href="#top"><span class="brand-mark"><CubeTransparent :size="20" weight="bold" /></span><span>Панель</span></a>
        <p class="kit-nav-label">Рабочее пространство</p>
        <nav class="kit-nav">
          <a class="is-current" href="#components"><Gauge :size="20" />Обзор UI</a>
          <a href="#forms"><SlidersHorizontal :size="18" />Формы</a>
          <a href="#data"><Table :size="19" />Данные</a>
          <a href="#overlays"><Browsers :size="19" />Окна</a>
        </nav>
        <div class="kit-sidebar-bottom"><span class="kit-avatar">А</span><span><strong>Андрей</strong><small>Администратор</small></span><DotsThree :size="21" /></div>
      </aside>

      <div class="kit-main">
        <header class="kit-topbar">
          <button class="kit-icon-btn mobile-menu-trigger" aria-label="Открыть меню" @click="drawerOpen = true"><SidebarSimple :size="21" /></button>
          <div class="kit-breadcrumb"><span>Панель</span><span class="crumb-sep">/</span><strong>UI-система</strong></div>
          <div class="kit-top-actions"><button class="kit-icon-btn" aria-label="Поиск"><MagnifyingGlass :size="19" /></button><button class="kit-icon-btn" aria-label="Уведомления"><Bell :size="19" /><i></i></button><span class="kit-avatar">А</span></div>
        </header>

        <main id="top" class="kit-content">
          <section class="kit-page-intro">
            <div class="kit-overline"><span class="overline-dot"></span>БИБЛИОТЕКА ИНТЕРФЕЙСА</div>
            <h1>Система<br class="mobile-break" /> компонентов</h1>
            <p>Тихий тёмный интерфейс для ежедневной работы. Здесь собраны базовые элементы будущей админки.</p>
            <div class="intro-meta"><span><span class="status-dot"></span>Тёмная тема</span><span>Мобильный приоритет</span><span>Интер · Variable</span></div>
          </section>

          <section id="tokens" class="kit-section">
            <div class="section-heading"><div><span class="section-index">01</span><h2>Основа</h2></div><p>Цвета, текст и ритм</p></div>
            <div class="foundation-grid">
              <article class="kit-card palette-card">
                <div class="card-title-row"><div><h3>Цвета</h3><p>Нейтральная база · один акцент</p></div><span class="component-count">6 токенов</span></div>
                <div class="palette-list">
                  <div class="swatch-row"><span class="swatch sw-bg"></span><span><strong>Фон</strong><small>Рабочее пространство</small></span><code>#0C0D0F</code></div>
                  <div class="swatch-row"><span class="swatch sw-surface"></span><span><strong>Поверхность</strong><small>Карточки и панели</small></span><code>#17181B</code></div>
                  <div class="swatch-row"><span class="swatch sw-raised"></span><span><strong>Поднятая</strong><small>Поля и вложенные блоки</small></span><code>#202126</code></div>
                  <div class="swatch-row"><span class="swatch sw-line"></span><span><strong>Граница</strong><small>Тонкий разделитель</small></span><code>#303137</code></div>
                  <div class="swatch-row"><span class="swatch sw-accent"></span><span><strong>Акцент</strong><small>Выбор и главное действие</small></span><code>#AEB1D6</code></div>
                  <div class="swatch-row"><span class="swatch sw-danger"></span><span><strong>Опасность</strong><small>Ошибки и удаление</small></span><code>#D9828B</code></div>
                </div>
              </article>
              <article class="kit-card type-card">
                <div class="card-title-row"><div><h3>Типографика</h3><p>Inter · ровная и функциональная</p></div><span class="component-count">6 уровней</span></div>
                <div class="type-scale">
                  <div><span>H1 · 32 / 1.12</span><h1 class="demo-h1">Рабочее пространство</h1></div>
                  <div><span>H2 · 25 / 1.2</span><h2 class="demo-h2">Управление подписками</h2></div>
                  <div><span>H3 · 20 / 1.3</span><h3 class="demo-h3">Состояние системы</h3></div>
                  <div><span>H4 · 17 / 1.35</span><h4 class="demo-h4">Параметры доступа</h4></div>
                  <div><span>H5 · 15 / 1.4</span><h5 class="demo-h5">История операций</h5></div>
                  <div><span>H6 · 13 / 1.45</span><h6 class="demo-h6">Срок действия</h6></div>
                </div>
                <p class="body-example">Обычный текст остаётся спокойным и читаемым. Вторичная информация светлее не за счёт прозрачности, а за счёт фиксированной палитры.</p>
                <div class="type-foot"><span>Основной текст · 15 / 1.6</span><span>Подпись · 12 / 1.45</span></div>
              </article>
            </div>
            <article class="kit-card spacing-card">
              <div class="card-title-row"><div><h3>Размеры и форма</h3><p>Повторяемый ритм без случайных значений</p></div></div>
              <div class="token-grid">
                <div class="token-measure"><span>Отступы</span><div class="spacing-bars"><i style="--w:4px"></i><i style="--w:8px"></i><i style="--w:12px"></i><i style="--w:16px"></i><i style="--w:24px"></i><i style="--w:32px"></i></div><small>4 · 8 · 12 · 16 · 24 · 32 px</small></div>
                <div class="token-measure"><span>Скругления</span><div class="radius-samples"><i class="r-sm"></i><i class="r-md"></i><i class="r-lg"></i><i class="r-xl"></i></div><small>8 · 12 · 16 · 22 px</small></div>
                <div class="token-measure"><span>Границы</span><div class="border-samples"><i></i><i></i><i></i></div><small>1 px · тихий контраст · без теней</small></div>
                <div class="token-measure"><span>Движение</span><div class="motion-sample"><span><ArrowsClockwise :size="15" /> 180 ms</span></div><small>Коротко · только в ответ на действие</small></div>
              </div>
            </article>
          </section>

          <section id="components" class="kit-section">
            <div class="section-heading"><div><span class="section-index">02</span><h2>Действия</h2></div><p>Кнопки и переключение контекста</p></div>
            <div class="component-grid">
              <article class="kit-card"><div class="card-title-row"><div><h3>Кнопки</h3><p>Высота 44 px · ясные состояния</p></div></div>
                <div class="button-stack">
                  <div class="button-sample"><button class="kit-button primary"><Plus :size="17" weight="bold" />Создать тариф</button><span>Первичная</span></div>
                  <div class="button-sample"><button class="kit-button secondary">Обновить список</button><span>Вторичная</span></div>
                  <div class="button-sample"><button class="kit-button active-button" :aria-pressed="buttonActive" @click="buttonActive = !buttonActive"><Check :size="15" />{{ buttonActive ? 'Выбрано' : 'Выбрать' }}</button><span>Активная</span></div>
                  <div class="button-sample"><button class="kit-button subtle">Отменить</button><span>Обычная</span></div>
                  <div class="button-sample"><button class="kit-button danger"><Trash :size="16" />Удалить тариф</button><span>Опасная</span></div>
                  <div class="button-sample"><button class="kit-button secondary" disabled>Недоступно</button><span>Неактивная</span></div>
                </div>
                <div class="button-states"><button class="kit-button primary">Наведите или нажмите</button><span>Фокус с клавиатуры виден отдельно</span></div>
              </article>
              <article class="kit-card"><div class="card-title-row"><div><h3>Вкладки</h3><p>Локальное переключение раздела</p></div></div>
                <div class="segmented" role="tablist" aria-label="Пример вкладок"><button role="tab" :aria-selected="activeTab === 'overview'" @click="activeTab = 'overview'">Обзор</button><button role="tab" :aria-selected="activeTab === 'history'" @click="activeTab = 'history'">История</button></div>
                <div class="tab-preview"><span class="tab-icon"><ChartLineUp :size="20" /></span><div><strong>{{ activeTab === 'overview' ? 'Краткая сводка' : 'Последние операции' }}</strong><p>{{ activeTab === 'overview' ? 'Состояние сервиса и ключевые показатели.' : 'Покупка тарифа · сегодня, 12:48' }}</p></div></div>
              </article>
              <article id="overlays" class="kit-card"><div class="card-title-row"><div><h3>Аккордеон</h3><p>Ответ появляется в контексте</p></div></div>
                <details class="kit-accordion" open><summary><span>Как меняется срок подписки?</span><CaretDown :size="17" /></summary><p>Новый срок добавляется к оставшемуся. История платежей хранится отдельно и не меняется.</p></details>
                <details class="kit-accordion"><summary><span>Когда применяется тариф?</span><CaretDown :size="17" /></summary><p>Опубликованный тариф доступен для новых покупок сразу после подтверждения.</p></details>
              </article>
              <article class="kit-card"><div class="card-title-row"><div><h3>Переключатель</h3><p>Настройка с мгновенным состоянием</p></div></div>
                <label class="switch-row"><span><strong>Напоминания клиентам</strong><small>За три дня до окончания подписки</small></span><button class="kit-switch" :class="{ on: reminders }" role="switch" :aria-checked="reminders" aria-label="Напоминания клиентам" @click="reminders = !reminders"><i></i></button></label>
                <label class="switch-row"><span><strong>Тестовый режим</strong><small>Отключён для этой среды</small></span><button class="kit-switch" :class="{ on: testMode }" role="switch" :aria-checked="testMode" aria-label="Тестовый режим" @click="testMode = !testMode"><i></i></button></label>
              </article>
            </div>
          </section>

          <section id="forms" class="kit-section">
            <div class="section-heading"><div><span class="section-index">03</span><h2>Формы</h2></div><p>Поля и выбор значений</p></div>
            <div class="component-grid">
              <article class="kit-card form-card"><div class="card-title-row"><div><h3>Поля ввода</h3><p>Постоянная подпись · контрастный фокус</p></div></div>
                <label class="kit-field"><span>Поиск клиента</span><div class="field-control search-control"><MagnifyingGlass :size="18" /><input v-model="search" type="search" placeholder="Имя, email или UUID" /><kbd>⌘ K</kbd></div></label>
                <label class="kit-field"><span>Название тарифа</span><input v-model="planName" class="field-control" type="text" placeholder="Например, Команда" /></label>
                <label class="kit-field"><span>Срок действия</span><div class="field-control date-control"><input aria-label="Дата окончания" type="date" value="2027-03-09" /><CalendarDots :size="19" /></div></label>
                <label class="kit-field"><span>Описание</span><textarea class="field-control textarea-control" rows="3" placeholder="Коротко опишите назначение тарифа"></textarea><small>Текст увидят администраторы при выборе тарифа.</small></label>
                <label class="kit-field"><span>Тип доступа</span><div class="select-wrap"><select class="field-control"><option>Основная подписка</option><option>Обходной трафик</option><option>Пробный доступ</option></select><CaretDown :size="16" /></div></label>
              </article>
              <article class="kit-card form-card"><div class="card-title-row"><div><h3>Выбор параметров</h3><p>Активное состояние видно без яркой заливки</p></div></div>
                <fieldset class="field-group"><legend>Период оплаты</legend><div class="choice-grid"><label class="choice-tile" :class="{ selected: period === 'month' }"><input v-model="period" type="radio" value="month" /><span>1 месяц</span><small>199 ₽</small><CheckCircle v-if="period === 'month'" :size="18" weight="fill" /></label><label class="choice-tile" :class="{ selected: period === 'year' }"><input v-model="period" type="radio" value="year" /><span>1 год</span><small>1 990 ₽</small><CheckCircle v-if="period === 'year'" :size="18" weight="fill" /></label></div></fieldset>
                <fieldset class="field-group"><legend>Доступные устройства</legend><label v-for="device in deviceOptions" :key="device.id" class="check-row"><input v-model="devices" type="checkbox" :value="device.id" /><span class="fake-check"><Check :size="13" weight="bold" /></span><span><strong>{{ device.name }}</strong><small>{{ device.note }}</small></span></label></fieldset>
                <label class="field-error-demo"><span>Email для уведомлений</span><input class="field-control error-control" type="email" value="andrey@" aria-invalid="true"/><small>Введите адрес в формате name@example.com</small></label>
              </article>
            </div>
          </section>

          <section class="kit-section">
            <div class="section-heading"><div><span class="section-index">04</span><h2>Карточки</h2></div><p>Сводная информация и статус</p></div>
            <div class="component-grid">
              <article class="kit-card plan-card"><div class="plan-top"><span class="plan-tag"><span class="status-dot"></span>Доступен</span><button class="kit-icon-btn" aria-label="Другие действия"><DotsThree :size="20" /></button></div><div class="plan-main"><div><h3>Профессиональный</h3><p>Подходит для небольшой команды</p></div><div class="plan-price"><strong>599 ₽</strong><span>/ 3 месяца</span></div></div><div class="plan-facts"><span><Check :size="15" />До 3 устройств</span><span><Check :size="15" />Все основные серверы</span></div><div class="plan-bottom"><span>Обновлён 9 декабря 2026</span><button class="kit-button secondary">Изменить тариф</button></div></article>
              <article class="kit-card data-card"><div class="card-title-row"><div><h3>Использование</h3><p>Трафик за текущий месяц</p></div><span class="quiet-icon"><ChartLineUp :size="20" /></span></div><div class="metric-value">18,4 <span>ГБ</span></div><div class="usage-track"><span></span></div><div class="metric-foot"><span>из 30 ГБ</span><span>61% лимита</span></div></article>
            </div>
          </section>

          <section id="data" class="kit-section">
            <div class="section-heading"><div><span class="section-index">05</span><h2>Табличные данные</h2></div><p>На узком экране — прокрутка внутри таблицы</p></div>
            <article class="kit-card table-card"><div class="card-title-row"><div><h3>Последние платежи</h3><p>3 операции · обновлено только что</p></div><button class="kit-button secondary">Скачать CSV</button></div><div class="table-scroll"><table class="kit-table"><thead><tr><th>Клиент</th><th>Тариф</th><th>Дата</th><th>Сумма</th><th>Статус</th></tr></thead><tbody><tr><td><span class="table-person"><i>АИ</i><span><strong>Андрей Иванов</strong><small>andrey@example.test</small></span></span></td><td>3 месяца</td><td>9 дек, 12:48</td><td class="amount">599 ₽</td><td><span class="table-status complete">Оплачен</span></td></tr><tr><td><span class="table-person"><i>МК</i><span><strong>Мария Кузнецова</strong><small>maria@example.test</small></span></span></td><td>1 месяц</td><td>9 дек, 11:22</td><td class="amount">199 ₽</td><td><span class="table-status pending">Проверяется</span></td></tr><tr><td><span class="table-person"><i>ДП</i><span><strong>Дмитрий Петров</strong><small>dmitry@example.test</small></span></span></td><td>1 год</td><td>8 дек, 18:05</td><td class="amount">1 990 ₽</td><td><span class="table-status complete">Оплачен</span></td></tr></tbody></table></div><div class="table-footer"><span>Показаны записи 1–3 из 128</span><div><button class="kit-icon-btn" aria-label="Предыдущая страница" disabled><CaretLeft :size="17" /></button><button class="kit-icon-btn" aria-label="Следующая страница"><CaretRight :size="17" /></button></div></div></article>
          </section>

          <section class="kit-section">
            <div class="section-heading"><div><span class="section-index">06</span><h2>Окна и навигация</h2></div><p>Мобильный drawer и подтверждение</p></div>
            <div class="component-grid">
              <article class="kit-card"><div class="card-title-row"><div><h3>Боковое меню</h3><p>На телефоне открывается поверх страницы</p></div></div><div class="menu-preview"><div class="mini-menu-top"><span class="brand-mark"><CubeTransparent :size="19" weight="bold" /></span><strong>Панель</strong><span class="mini-menu-close"><X :size="17" /></span></div><a class="active" href="#components"><Gauge :size="18" />Обзор UI</a><a href="#data"><UsersFour :size="18" />Клиенты <span>128</span></a><a href="#data"><Receipt :size="18" />Платежи</a><a href="#forms"><GearFine :size="18" />Настройки</a></div><button class="kit-button secondary full-button" @click="drawerOpen = true"><SidebarSimple :size="19" />Открыть мобильное меню</button></article>
              <article class="kit-card"><div class="card-title-row"><div><h3>Модальное окно</h3><p>Заголовок, содержимое и явные действия</p></div></div><div class="modal-mini"><div class="modal-mini-top"><span class="modal-mini-title"><span class="modal-mini-icon"><Plus :size="15" /></span>Новый тариф</span><X :size="17" /></div><p>Добавьте тариф с собственными условиями доступа.</p><div class="modal-mini-actions"><button class="kit-button subtle">Отмена</button><button class="kit-button primary">Продолжить</button></div></div><button class="kit-button secondary full-button" @click="modalOpen = true">Открыть модальное окно</button></article>
            </div>
          </section>

          <section class="kit-section">
            <div class="section-heading"><div><span class="section-index">07</span><h2>Состояния и сообщения</h2></div><p>Что видит администратор при каждом результате</p></div>
            <article class="kit-card state-demo-card">
              <div class="card-title-row"><div><h3>Состояние списка</h3><p>Переключите пример, чтобы увидеть разные ответы интерфейса</p></div></div>
              <div class="segmented state-switcher" role="tablist" aria-label="Состояние списка">
                <button v-for="item in stateOptions" :key="item.id" role="tab" :aria-selected="stateMode === item.id" @click="stateMode = item.id">{{ item.label }}</button>
              </div>
              <div v-if="stateMode === 'loading'" class="state-panel skeleton-panel" role="status" aria-label="Загрузка данных">
                <span class="skeleton-mark"></span><div class="skeleton-copy"><i></i><i></i></div><i class="skeleton-line"></i><i class="skeleton-line short"></i>
              </div>
              <div v-else-if="stateMode === 'empty'" class="state-panel empty-panel"><span class="state-icon"><FileSearch :size="25" /></span><strong>Клиенты не найдены</strong><p>Измените запрос или очистите фильтры.</p><button class="kit-button secondary" @click="filterSearch = ''; filterStatus = 'all'">Сбросить фильтры</button></div>
              <div v-else-if="stateMode === 'error'" class="state-panel error-panel" role="alert"><span class="state-icon"><WarningCircle :size="25" /></span><strong>Не удалось загрузить список</strong><p>Проверьте соединение и попробуйте ещё раз.</p><button class="kit-button secondary" @click="retryDemo">{{ retrying ? 'Обновляем…' : 'Повторить загрузку' }}</button></div>
              <div v-else class="inline-alert success-alert" role="status"><CheckCircle :size="20" /><span><strong>Список обновлён</strong><small>Данные актуальны на 12:48</small></span><button class="kit-icon-btn" aria-label="Закрыть сообщение"><X :size="18" /></button></div>
            </article>
            <div class="component-grid state-grid">
              <article class="kit-card"><div class="card-title-row"><div><h3>Уведомления</h3><p>Текст коротко объясняет результат и следующий шаг</p></div></div><div class="alert-stack"><div class="inline-alert success-alert"><CheckCircle :size="20" /><span><strong>Изменения сохранены</strong><small>Новые параметры уже применены.</small></span></div><div class="inline-alert warning-alert"><Info :size="20" /><span><strong>Проверка платежа</strong><small>Обычно занимает несколько минут.</small></span></div><div class="inline-alert danger-alert"><WarningCircle :size="20" /><span><strong>Действие не выполнено</strong><small>Обновите данные и попробуйте снова.</small></span></div></div></article>
              <article class="kit-card"><div class="card-title-row"><div><h3>Статусы и toast</h3><p>Статус остаётся рядом с объектом, toast подтверждает действие</p></div></div><div class="status-pills"><span class="status-pill status-active"><i></i>Активен</span><span class="status-pill status-pending"><i></i>Ожидает</span><span class="status-pill status-disabled"><i></i>Отключён</span><span class="status-pill status-failed"><i></i>Ошибка</span></div><div class="toast-demo-region"><Transition name="toast-demo"><div v-if="demoToast" class="demo-toast" role="status"><CheckCircle :size="19" /><span><strong>{{ demoToast }}</strong><small>Только что</small></span><button class="kit-icon-btn" aria-label="Закрыть уведомление" @click="demoToast = ''"><X :size="16" /></button></div></Transition><button class="kit-button secondary full-button" @click="showDemoToast">Показать toast</button></div></article>
            </div>
            <article class="kit-card confirmation-card"><div class="card-title-row"><div><h3>Подтверждение опасного действия</h3><p>Показываем последствия до того, как действие выполнено</p></div></div><div class="confirmation-preview"><span class="danger-symbol"><WarningCircle :size="22" /></span><div><strong>Отключить тариф?</strong><p>Новые покупки остановятся. Уже оплаченный доступ клиентов сохранится.</p></div><button class="kit-button danger" @click="confirmOpen = true"><Trash :size="16" />Отключить тариф</button></div></article>
          </section>

          <section class="kit-section">
            <div class="section-heading"><div><span class="section-index">08</span><h2>Фильтры и список</h2></div><p>Компактный вариант для мобильного экрана</p></div>
            <article class="kit-card client-list-card"><div class="card-title-row"><div><h3>Клиенты</h3><p>{{ filteredClients.length }} записи в текущей выборке</p></div><button class="kit-icon-btn" aria-label="Сбросить фильтры" @click="resetClientFilters"><ArrowsClockwise :size="19" /></button></div>
              <div class="client-filters"><label class="field-control search-control"><MagnifyingGlass :size="19" /><input v-model="filterSearch" type="search" placeholder="Имя или email" /><button v-if="filterSearch" class="clear-search" aria-label="Очистить поиск" @click="filterSearch = ''"><X :size="16" /></button></label><div class="filter-line"><div class="filter-chips" aria-label="Фильтр по статусу"><button v-for="item in clientFilters" :key="item.id" :aria-pressed="filterStatus === item.id" @click="filterStatus = item.id; currentPage = 1">{{ item.label }}</button></div><label class="sort-select"><span>Сортировка</span><select v-model="clientSort"><option value="name">По имени</option><option value="recent">Сначала новые</option></select><CaretDown :size="15" /></label></div></div>
              <div v-if="visibleClients.length" class="client-list"><article v-for="client in visibleClients" :key="client.email" class="client-row"><span class="client-avatar">{{ client.initials }}</span><span class="client-identity"><strong>{{ client.name }}</strong><small>{{ client.email }}</small></span><span class="client-status" :class="client.status === 'Активен' ? 'is-active' : 'is-paused'"><i></i>{{ client.status }}</span><button class="kit-icon-btn client-more" :aria-label="'Действия: ' + client.name"><DotsThreeOutline :size="20" /></button></article></div>
              <div v-else class="list-empty"><FileSearch :size="22" /><span>По этим условиям клиентов нет</span><button class="kit-text-button" @click="resetClientFilters">Очистить фильтры</button></div>
              <div class="pagination"><span>Страница {{ currentPage }} из {{ pageCount }}</span><div><button class="kit-icon-btn" aria-label="Предыдущая страница" :disabled="currentPage <= 1" @click="currentPage--"><CaretLeft :size="18" /></button><button class="kit-icon-btn" aria-label="Следующая страница" :disabled="currentPage >= pageCount" @click="currentPage++"><CaretRight :size="18" /></button></div></div>
            </article>
          </section>

          <section class="kit-section">
            <div class="section-heading"><div><span class="section-index">09</span><h2>Рабочие сценарии</h2></div><p>Паттерны для реальных задач администратора</p></div>
            <div class="component-grid workflow-grid">
              <article class="kit-card save-pattern-card">
                <div class="card-title-row"><div><h3>Несохранённые изменения</h3><p>Панель появляется, когда форма изменена</p></div><button class="kit-switch" :class="{ on: unsavedChanges }" role="switch" :aria-checked="unsavedChanges" aria-label="Показать несохранённые изменения" @click="unsavedChanges = !unsavedChanges"><i></i></button></div>
                <div class="settings-preview"><span class="preview-label">Настройки уведомлений</span><div><strong>Напоминать об окончании</strong><span>{{ unsavedChanges ? 'За 3 дня до даты' : 'Отключено' }}</span></div><div><strong>Проверять статус платежа</strong><span>Автоматически</span></div><div class="savebar-demo" :class="{ 'is-saved': !unsavedChanges }"><span>{{ unsavedChanges ? 'Есть несохранённые изменения' : 'Все изменения сохранены' }}</span><div><button class="kit-button subtle" @click="unsavedChanges = false">Отменить</button><button class="kit-button primary" :disabled="!unsavedChanges" @click="saveDemoSettings">Сохранить</button></div></div></div>
              </article>

              <article class="kit-card detail-pattern-card">
                <div class="card-title-row"><div><h3>Детали без потери контекста</h3><p>Запись открывается поверх списка</p></div></div>
                <div class="record-preview"><span class="client-avatar">АИ</span><span class="client-identity"><strong>Андрей Иванов</strong><small>andrey@example.test · клиент</small></span><button class="kit-button secondary" @click="detailOpen = true"><Eye :size="17" />Открыть</button></div>
                <p class="pattern-note">При закрытии сохраняются позиция списка и выбранные фильтры.</p>
              </article>

              <article class="kit-card actions-pattern-card">
                <div class="card-title-row"><div><h3>Действия записи</h3><p>На телефоне действия открываются отдельным листом</p></div></div>
                <div class="record-preview action-record"><span class="client-avatar">МП</span><span class="client-identity"><strong>Мария Петрова</strong><small>Подписка до 9 марта</small></span><button class="kit-icon-btn" aria-label="Открыть действия записи" @click="rowActionsOpen = true"><DotsThreeOutline :size="22" /></button></div>
                <button class="kit-button secondary full-button" @click="rowActionsOpen = true">Показать мобильные действия</button>
              </article>

              <article class="kit-card bulk-pattern-card">
                <div class="card-title-row"><div><h3>Массовые действия</h3><p>Панель появляется после выбора записей</p></div><span class="component-count">{{ selectedBulk.length }} выбрано</span></div>
                <div class="bulk-list"><label v-for="item in bulkItems" :key="item.id" class="bulk-row"><input v-model="selectedBulk" type="checkbox" :value="item.id" /><span class="fake-check"><Check :size="13" weight="bold" /></span><span><strong>{{ item.name }}</strong><small>{{ item.detail }}</small></span></label></div>
                <Transition name="toast-demo"><div v-if="selectedBulk.length" class="bulk-toolbar"><span>{{ selectedBulk.length }} записи выбраны</span><button class="kit-button danger" @click="selectedBulk = []; showDemoToast('Выбранные записи отключены')"><Trash :size="15" />Отключить</button></div></Transition>
              </article>

              <article class="kit-card upload-pattern-card">
                <div class="card-title-row"><div><h3>Загрузка вложений</h3><p>Выбор файла, ход загрузки и результат</p></div></div>
                <label v-if="uploadState === 'idle'" class="upload-dropzone"><input type="file" accept="image/*,.pdf,.txt,.doc,.docx" @change="onDemoFileChange" /><span class="upload-icon"><UploadSimple :size="24" /></span><strong>Выберите файл</strong><small>Изображение или документ · до 10 МБ</small><span class="kit-button secondary">Обзор файлов</span></label>
                <div v-else class="upload-file-state" :class="'upload-' + uploadState"><span class="upload-icon"><UploadSimple :size="22" /></span><span class="upload-file-copy"><strong>{{ uploadName }}</strong><small>{{ uploadState === 'uploading' ? 'Загружаем файл…' : uploadState === 'done' ? 'Файл готов' : 'Файл больше 10 МБ' }}</small><i v-if="uploadState !== 'error'"><b :class="{ complete: uploadState === 'done' }"></b></i></span><button class="kit-icon-btn" aria-label="Убрать файл" @click="clearDemoFile"><X :size="18" /></button></div>
                <p class="pattern-note">Демо показывает интерфейс состояния. Файл никуда не отправляется.</p>
              </article>
            </div>
          </section>

          <footer class="kit-footer"><span class="brand-mark"><CubeTransparent :size="18" weight="bold" /></span><span>UI-система · версия 1.0</span><span>Обновлено 13 декабря 2026</span></footer>
        </main>
      </div>
    </div>

    <Transition name="kit-overlay"><div v-if="drawerOpen" class="kit-overlay" @click.self="drawerOpen = false"><aside class="kit-drawer" aria-label="Мобильное меню"><div class="drawer-heading"><a class="kit-brand" href="#top" @click="drawerOpen = false"><span class="brand-mark"><CubeTransparent :size="20" weight="bold" /></span><span>Панель</span></a><button class="kit-icon-btn" aria-label="Закрыть меню" @click="drawerOpen = false"><X :size="20" /></button></div><p class="kit-nav-label">Рабочее пространство</p><nav class="kit-nav"><a class="is-current" href="#components" @click="drawerOpen = false"><Gauge :size="20" />Обзор UI</a><a href="#forms" @click="drawerOpen = false"><SlidersHorizontal :size="20" />Формы</a><a href="#data" @click="drawerOpen = false"><Table :size="20" />Данные</a><a href="#overlays" @click="drawerOpen = false"><Browsers :size="20" />Окна</a></nav><div class="drawer-user"><span class="kit-avatar">А</span><span><strong>Андрей</strong><small>Администратор</small></span></div></aside></div></Transition>
    <Transition name="kit-overlay"><div v-if="modalOpen" class="kit-overlay modal-overlay" @click.self="modalOpen = false"><section class="kit-modal" role="dialog" aria-modal="true" aria-labelledby="modal-title"><div class="modal-grabber"></div><header class="modal-header"><h2 id="modal-title">Создать новый тариф?</h2><button class="kit-icon-btn" aria-label="Закрыть" @click="modalOpen = false"><X :size="19" /></button></header><p>Тариф появится в каталоге после сохранения. Перед публикацией можно проверить группы серверов и цену.</p><label class="kit-field"><span>Название тарифа</span><input class="field-control" type="text" value="Команда" /></label><div class="modal-actions"><button class="kit-button secondary" @click="modalOpen = false">Отмена</button><button class="kit-button primary" @click="modalOpen = false">Создать тариф</button></div></section></div></Transition>
    <Transition name="kit-overlay"><div v-if="confirmOpen" class="kit-overlay modal-overlay" @click.self="confirmOpen = false"><section class="kit-modal confirm-modal" role="alertdialog" aria-modal="true" aria-labelledby="confirm-title"><div class="modal-grabber"></div><header class="modal-header"><h2 id="confirm-title">Отключить тариф?</h2><button class="kit-icon-btn" aria-label="Закрыть" @click="confirmOpen = false"><X :size="19" /></button></header><p>Тариф перестанет появляться в новых покупках. Доступ текущих клиентов останется активным.</p><div class="modal-actions"><button class="kit-button secondary" @click="confirmOpen = false">Оставить тариф</button><button class="kit-button danger" @click="confirmOpen = false; showDemoToast('Тариф отключён')"><Trash :size="16" />Отключить</button></div></section></div></Transition>
    <Transition name="kit-overlay"><div v-if="detailOpen" class="kit-overlay detail-overlay" @click.self="detailOpen = false"><aside class="record-drawer" role="dialog" aria-modal="true" aria-labelledby="record-title"><header><button class="kit-icon-btn back-button" aria-label="Назад" @click="detailOpen = false"><ArrowLeft :size="20" /></button><div><strong id="record-title">Андрей Иванов</strong><small>Клиент · зарегистрирован 9 декабря</small></div><button class="kit-icon-btn" aria-label="Закрыть" @click="detailOpen = false"><X :size="19" /></button></header><div class="record-drawer-content"><span class="record-section-label">ПОДПИСКА</span><div class="detail-value"><span>Статус</span><strong class="status-pill status-active"><i></i>Активна</strong></div><div class="detail-value"><span>Тариф</span><strong>Профессиональный</strong></div><div class="detail-value"><span>Действует до</span><strong>9 марта 2027</strong></div><span class="record-section-label">КОНТАКТЫ</span><div class="detail-value"><span>Email</span><strong>andrey@example.test</strong></div><div class="record-activity"><span class="status-dot"></span><div><strong>Продлил подписку</strong><small>9 декабря · 12:48 · 599 ₽</small></div></div></div><footer class="record-drawer-actions"><button class="kit-button secondary" @click="detailOpen = false">Закрыть</button><button class="kit-button primary" @click="detailOpen = false; showDemoToast('Карточка клиента открыта')">Перейти к клиенту</button></footer></aside></div></Transition>
    <Transition name="kit-overlay"><div v-if="rowActionsOpen" class="kit-overlay action-sheet-overlay" @click.self="rowActionsOpen = false"><section class="row-action-sheet" role="dialog" aria-modal="true" aria-labelledby="row-action-title"><div class="modal-grabber"></div><header><strong id="row-action-title">Мария Петрова</strong><button class="kit-icon-btn" aria-label="Закрыть" @click="rowActionsOpen = false"><X :size="19" /></button></header><button @click="rowActionsOpen = false; detailOpen = true"><Eye :size="19" />Открыть карточку</button><button @click="rowActionsOpen = false; showDemoToast('Ссылка скопирована')"><ArrowsClockwise :size="19" />Скопировать ссылку</button><button class="destructive-action" @click="rowActionsOpen = false; confirmOpen = true"><Trash :size="19" />Отключить клиента</button></section></div></Transition>
  </div>
</template>

<script setup>
import { computed, onBeforeUnmount, provide, ref } from 'vue'
import '@/assets/admin-design-system.css'
import {
  PhArrowsClockwise as ArrowsClockwise,
  PhArrowLeft as ArrowLeft,
  PhBell as Bell,
  PhBrowsers as Browsers,
  PhCalendarDots as CalendarDots,
  PhCaretDown as CaretDown,
  PhCaretLeft as CaretLeft,
  PhCaretRight as CaretRight,
  PhChartLineUp as ChartLineUp,
  PhCheck as Check,
  PhCheckCircle as CheckCircle,
  PhCubeTransparent as CubeTransparent,
  PhDotsThree as DotsThree,
  PhGauge as Gauge,
  PhGearFine as GearFine,
  PhMagnifyingGlass as MagnifyingGlass,
  PhPlus as Plus,
  PhReceipt as Receipt,
  PhSidebarSimple as SidebarSimple,
  PhSlidersHorizontal as SlidersHorizontal,
  PhTable as Table,
  PhTrash as Trash,
  PhUsersFour as UsersFour,
  PhWarningCircle as WarningCircle,
  PhInfo as Info,
  PhUploadSimple as UploadSimple,
  PhEye as Eye,
  PhFileSearch as FileSearch,
  PhDotsThreeOutline as DotsThreeOutline,
  PhX as X,
} from '@phosphor-icons/vue'

provide('weight', 'bold')

const drawerOpen = ref(false)
const modalOpen = ref(false)
const confirmOpen = ref(false)
const detailOpen = ref(false)
const rowActionsOpen = ref(false)
const activeTab = ref('overview')
const buttonActive = ref(true)
const reminders = ref(true)
const testMode = ref(false)
const period = ref('month')
const devices = ref(['ios', 'android'])
const search = ref('')
const planName = ref('Профессиональный')
const stateMode = ref('ready')
const retrying = ref(false)
const demoToast = ref('')
const filterSearch = ref('')
const filterStatus = ref('all')
const clientSort = ref('name')
const currentPage = ref(1)
const selectedBulk = ref([])
const unsavedChanges = ref(true)
const uploadState = ref('idle')
const uploadName = ref('')
const pageSize = 4
let toastTimer
let retryTimer
let uploadTimer
const stateOptions = [
  { id: 'ready', label: 'Готово' },
  { id: 'loading', label: 'Загрузка' },
  { id: 'empty', label: 'Пусто' },
  { id: 'error', label: 'Ошибка' },
]
const clientFilters = [
  { id: 'all', label: 'Все' },
  { id: 'active', label: 'Активные' },
  { id: 'paused', label: 'Приостановлены' },
]
const clients = [
  { name: 'Андрей Иванов', email: 'andrey@example.test', initials: 'АИ', status: 'Активен', created: 6 },
  { name: 'Мария Кузнецова', email: 'maria@example.test', initials: 'МК', status: 'Активен', created: 5 },
  { name: 'Дмитрий Петров', email: 'dmitry@example.test', initials: 'ДП', status: 'Приостановлен', created: 4 },
  { name: 'Елена Смирнова', email: 'elena@example.test', initials: 'ЕС', status: 'Активен', created: 3 },
  { name: 'Илья Волков', email: 'ilya@example.test', initials: 'ИВ', status: 'Приостановлен', created: 2 },
  { name: 'Ольга Морозова', email: 'olga@example.test', initials: 'ОМ', status: 'Активен', created: 1 },
]
const bulkItems = [
  { id: 'maria', name: 'Мария Петрова', detail: 'Подписка до 9 марта' },
  { id: 'dmitry', name: 'Дмитрий Соколов', detail: 'Подписка до 18 марта' },
  { id: 'elena', name: 'Елена Смирнова', detail: 'Подписка до 24 марта' },
]
const filteredClients = computed(() => {
  const query = filterSearch.value.trim().toLocaleLowerCase('ru')
  return clients
    .filter((client) => filterStatus.value === 'all' || (filterStatus.value === 'active' ? client.status === 'Активен' : client.status !== 'Активен'))
    .filter((client) => !query || `${client.name} ${client.email}`.toLocaleLowerCase('ru').includes(query))
    .sort((a, b) => clientSort.value === 'recent' ? b.created - a.created : a.name.localeCompare(b.name, 'ru'))
})
const pageCount = computed(() => Math.max(1, Math.ceil(filteredClients.value.length / pageSize)))
const visibleClients = computed(() => filteredClients.value.slice((currentPage.value - 1) * pageSize, currentPage.value * pageSize))
const deviceOptions = [
  { id: 'ios', name: 'iOS', note: 'iPhone и iPad' },
  { id: 'android', name: 'Android', note: 'Телефоны и планшеты' },
  { id: 'desktop', name: 'Компьютеры', note: 'macOS и Windows' },
]

function showDemoToast(message = 'Настройки сохранены') {
  demoToast.value = message
  clearTimeout(toastTimer)
  toastTimer = setTimeout(() => { demoToast.value = '' }, 2800)
}

function retryDemo() {
  retrying.value = true
  clearTimeout(retryTimer)
  retryTimer = setTimeout(() => {
    retrying.value = false
    stateMode.value = 'ready'
  }, 900)
}

function resetClientFilters() {
  filterSearch.value = ''
  filterStatus.value = 'all'
  clientSort.value = 'name'
  currentPage.value = 1
}

function saveDemoSettings() {
  unsavedChanges.value = false
  showDemoToast('Изменения сохранены')
}

function onDemoFileChange(event) {
  const file = event.target.files?.[0]
  if (!file) return
  clearTimeout(uploadTimer)
  if (file.size > 10 * 1024 * 1024) {
    uploadState.value = 'error'
    uploadName.value = file.name
    return
  }
  uploadName.value = file.name
  uploadState.value = 'uploading'
  uploadTimer = setTimeout(() => { uploadState.value = 'done' }, 1100)
}

function clearDemoFile() {
  clearTimeout(uploadTimer)
  uploadName.value = ''
  uploadState.value = 'idle'
}

onBeforeUnmount(() => {
  clearTimeout(toastTimer)
  clearTimeout(retryTimer)
  clearTimeout(uploadTimer)
})
</script>

<style>
.admin-kit {
  --kit-bg: #0c0d0f;
  --kit-surface: #17181b;
  --kit-raised: #202126;
  --kit-field: #111215;
  --kit-line: #303137;
  --kit-line-soft: #25262b;
  --kit-text: #f1f1f3;
  --kit-muted: #a0a1a8;
  --kit-dim: #73757e;
  --kit-accent: #aeb1d6;
  --kit-accent-bg: #2a2b39;
  --kit-danger: #d9828b;
  --kit-danger-bg: #322126;
  --kit-success: #87b9a2;
  --kit-warning: #d1aa76;
  min-height: 100dvh;
  background: var(--kit-bg);
  color: var(--kit-text);
  font-family: Inter, -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif;
  font-size: 14px;
  line-height: 1.55;
  -webkit-font-smoothing: antialiased;
  color-scheme: dark;
}
.admin-kit * { box-sizing: border-box; }
.admin-kit button, .admin-kit input, .admin-kit textarea, .admin-kit select { font: inherit; }
.admin-kit button { color: inherit; }
.kit-app { min-height: 100dvh; }
.kit-sidebar { display: none; }
.kit-main { min-width: 0; }
.kit-topbar { height: 62px; padding: 0 18px; display: flex; align-items: center; gap: 15px; border-bottom: 1px solid var(--kit-line-soft); background: rgba(12,13,15,.94); position: sticky; top: 0; z-index: 20; backdrop-filter: blur(16px); }
.kit-breadcrumb { display: flex; align-items: center; gap: 9px; min-width: 0; color: var(--kit-dim); font-size: 14px; }
.kit-breadcrumb strong { color: var(--kit-text); font-weight: 600; white-space: nowrap; }
.crumb-sep { color: #4b4c52; }
.kit-top-actions { margin-left: auto; display: flex; align-items: center; gap: 10px; }
.kit-top-actions .kit-avatar { display: none; }
.kit-icon-btn { width: 42px; height: 42px; display: inline-grid; place-items: center; flex: none; color: var(--kit-muted); background: transparent; border: 1px solid transparent; border-radius: 12px; cursor: pointer; transition: background .18s ease, color .18s ease, border-color .18s ease; position: relative; }
.kit-icon-btn:hover { background: var(--kit-raised); color: var(--kit-text); border-color: var(--kit-line); }
.kit-icon-btn:focus-visible, .kit-button:focus-visible, .segmented button:focus-visible, .kit-nav a:focus-visible { outline: 2px solid var(--kit-accent); outline-offset: 2px; }
.kit-top-actions .kit-icon-btn i { position: absolute; right: 9px; top: 8px; width: 6px; height: 6px; border-radius: 50%; background: var(--kit-warning); box-shadow: 0 0 0 2px var(--kit-bg); }
.mobile-menu-trigger { width: 40px; margin-left: -8px; }
.kit-content { width: min(100%, 1240px); padding: 0 18px calc(70px + env(safe-area-inset-bottom)); margin: 0 auto; }
.kit-page-intro { padding: 38px 0 30px; border-bottom: 1px solid var(--kit-line-soft); }
.kit-overline, .section-index { color: var(--kit-muted); font-size: 10px; font-weight: 650; letter-spacing: .12em; }
.kit-overline { display: flex; align-items: center; gap: 8px; }
.overline-dot, .status-dot { width: 7px; height: 7px; display: inline-block; background: var(--kit-accent); border-radius: 50%; }
.kit-page-intro h1 { font-size: clamp(31px, 8vw, 42px); line-height: 1.1; letter-spacing: -.045em; font-weight: 650; margin: 14px 0 11px; }
.mobile-break { display: initial; }
.kit-page-intro > p { color: var(--kit-muted); font-size: 15px; line-height: 1.65; max-width: 590px; margin: 0; }
.intro-meta { display: flex; flex-wrap: wrap; gap: 8px 18px; color: var(--kit-dim); font-size: 11px; margin-top: 19px; }
.intro-meta span:first-child { color: var(--kit-muted); display: inline-flex; align-items: center; gap: 7px; }
.intro-meta .status-dot { background: var(--kit-success); width: 6px; height: 6px; }
.kit-section { padding-top: 35px; scroll-margin-top: 78px; }
.section-heading { display: flex; align-items: end; justify-content: space-between; gap: 12px; margin-bottom: 16px; }
.section-heading > div { display: flex; align-items: baseline; gap: 10px; }
.section-index { color: var(--kit-dim); font-size: 10px; font-variant-numeric: tabular-nums; }
.section-heading h2 { font-size: 22px; line-height: 1.25; letter-spacing: -.03em; font-weight: 620; margin: 0; }
.section-heading > p { display: none; color: var(--kit-dim); font-size: 12px; margin: 0 0 2px; text-align: right; }
.foundation-grid, .component-grid { display: grid; gap: 12px; }
.kit-card { min-width: 0; border: 1px solid var(--kit-line); border-radius: 17px; background: var(--kit-surface); padding: 17px; }
.card-title-row { display: flex; justify-content: space-between; align-items: start; gap: 12px; margin-bottom: 18px; }
.card-title-row h3 { color: var(--kit-text); font-size: 15px; line-height: 1.35; font-weight: 620; margin: 0; letter-spacing: -.015em; }
.card-title-row p { color: var(--kit-dim); font-size: 11px; margin: 4px 0 0; }
.component-count { flex: none; color: var(--kit-dim); background: var(--kit-raised); border: 1px solid var(--kit-line-soft); border-radius: 7px; padding: 3px 7px; font-size: 10px; }
.palette-list { display: grid; }
.swatch-row { display: grid; grid-template-columns: 27px minmax(0,1fr) auto; align-items: center; gap: 10px; min-height: 52px; border-top: 1px solid var(--kit-line-soft); }
.swatch { width: 25px; height: 25px; border-radius: 7px; border: 1px solid rgba(255,255,255,.13); }
.sw-bg { background: #0c0d0f; }.sw-surface { background: #17181b; }.sw-raised { background: #202126; }.sw-line { background: #303137; }.sw-accent { background: #aeb1d6; }.sw-danger { background: #d9828b; }
.swatch-row strong, .swatch-row small, .kit-nav a span { display: block; }
.swatch-row strong { font-size: 12px; font-weight: 560; }
.swatch-row small { color: var(--kit-dim); font-size: 10px; margin-top: 1px; }
.swatch-row code { color: var(--kit-muted); font-family: inherit; font-size: 10px; font-variant-numeric: tabular-nums; }
.type-scale { display: grid; gap: 12px; }
.type-scale > div { display: grid; grid-template-columns: 88px minmax(0,1fr); align-items: baseline; gap: 8px; border-bottom: 1px solid var(--kit-line-soft); padding-bottom: 9px; }
.type-scale > div > span, .type-foot { color: var(--kit-dim); font-size: 10px; }
.type-scale h1,.type-scale h2,.type-scale h3,.type-scale h4,.type-scale h5,.type-scale h6 { margin: 0; color: var(--kit-text); letter-spacing: -.025em; }
.demo-h1 { font-size: 19px; line-height: 1.2; font-weight: 650; }.demo-h2 { font-size: 17px; line-height: 1.25; font-weight: 630; }.demo-h3 { font-size: 15px; line-height: 1.3; font-weight: 620; }.demo-h4 { font-size: 14px; line-height: 1.35; font-weight: 600; }.demo-h5 { font-size: 13px; line-height: 1.4; font-weight: 600; }.demo-h6 { font-size: 12px; line-height: 1.45; font-weight: 600; }
.body-example { color: var(--kit-muted); font-size: 13px; line-height: 1.65; margin: 15px 0 13px; }
.type-foot { border-top: 1px solid var(--kit-line-soft); padding-top: 10px; display: flex; justify-content: space-between; gap: 12px; }
.spacing-card { margin-top: 12px; }
.token-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 18px 12px; }
.token-measure { display: grid; gap: 7px; min-width: 0; }
.token-measure > span { color: var(--kit-text); font-size: 11px; font-weight: 570; }
.token-measure > small { color: var(--kit-dim); font-size: 9px; line-height: 1.4; }
.spacing-bars, .radius-samples, .border-samples { height: 27px; display: flex; align-items: center; gap: 6px; }
.spacing-bars i { display: block; width: var(--w); height: 17px; border-radius: 3px; background: #41434b; }
.radius-samples i { display: block; width: 26px; height: 25px; border: 1px solid #62646d; background: #25262a; }.r-sm { border-radius: 8px; }.r-md { border-radius: 12px; }.r-lg { border-radius: 16px; }.r-xl { border-radius: 22px; }
.border-samples i { display: block; width: 32px; height: 19px; border-radius: 5px; background: #202126; }.border-samples i:nth-child(1) { border: 1px solid #303137; }.border-samples i:nth-child(2) { border: 1px solid #484951; }.border-samples i:nth-child(3) { border: 1px dashed #484951; }
.motion-sample { height: 27px; display: flex; align-items: center; }.motion-sample span { display: inline-flex; align-items: center; gap: 7px; color: var(--kit-accent); font-size: 11px; }
.component-grid { grid-template-columns: 1fr; }
.button-stack { display: grid; gap: 8px; }
.button-sample { display: grid; grid-template-columns: minmax(0,1fr) 82px; gap: 9px; align-items: center; }
.button-sample > span { color: var(--kit-dim); font-size: 10px; }
.kit-button { min-height: 44px; display: inline-flex; align-items: center; justify-content: center; gap: 8px; padding: 0 14px; border: 1px solid transparent; border-radius: 11px; font-size: 12px; font-weight: 580; line-height: 1.25; cursor: pointer; transition: background .16s ease, border-color .16s ease, color .16s ease, transform .16s ease; }
.kit-button:active:not(:disabled) { transform: scale(.985); }
.kit-button.primary { background: var(--kit-accent); color: #16171b; border-color: #c1c3e0; }.kit-button.primary:hover { background: #c0c2df; }
.kit-button.secondary { background: #222328; color: var(--kit-text); border-color: #3a3b43; }.kit-button.secondary:hover { background: #2b2c32; border-color: #50515a; }
.kit-button.active-button { background: #292a35; color: #d2d3ed; border-color: #747791; box-shadow: inset 0 0 0 1px #aeb1d61c; }
.kit-button.subtle { color: var(--kit-muted); background: transparent; border-color: var(--kit-line); }.kit-button.subtle:hover { background: #202126; color: var(--kit-text); }
.kit-button.danger { background: var(--kit-danger-bg); color: #e7a5ac; border-color: #5b343b; }.kit-button.danger:hover { background: #41282e; }
.kit-button:disabled { opacity: .42; cursor: not-allowed; }
.button-states { margin-top: 14px; padding-top: 13px; border-top: 1px solid var(--kit-line-soft); display: grid; gap: 8px; }.button-states .kit-button { justify-self: start; }.button-states > span { color: var(--kit-dim); font-size: 10px; }
.segmented { display: grid; grid-template-columns: 1fr 1fr; padding: 4px; border: 1px solid var(--kit-line); border-radius: 12px; background: #111215; gap: 3px; }
.segmented button { min-height: 39px; border: 1px solid transparent; border-radius: 9px; color: var(--kit-muted); background: transparent; font-size: 12px; cursor: pointer; }
.segmented button[aria-selected="true"] { color: var(--kit-text); background: #282a31; border-color: #3a3c46; box-shadow: 0 1px 2px #0005; }
.tab-preview { min-height: 69px; display: flex; gap: 11px; align-items: center; margin-top: 14px; padding: 11px 12px; border: 1px solid var(--kit-line-soft); border-radius: 12px; background: #131417; }.tab-icon { color: var(--kit-accent); width: 34px; height: 34px; display: grid; place-items: center; border-radius: 9px; background: #242530; }.tab-preview strong { font-size: 12px; font-weight: 590; }.tab-preview p { color: var(--kit-dim); font-size: 10px; margin: 3px 0 0; }
.kit-accordion { border-top: 1px solid var(--kit-line-soft); }.kit-accordion:last-child { border-bottom: 1px solid var(--kit-line-soft); }.kit-accordion summary { min-height: 48px; display: flex; align-items: center; justify-content: space-between; gap: 12px; list-style: none; font-size: 12px; font-weight: 560; cursor: pointer; }.kit-accordion summary::-webkit-details-marker { display: none; }.kit-accordion summary svg { color: var(--kit-dim); transition: transform .2s ease; }.kit-accordion[open] summary svg { transform: rotate(180deg); }.kit-accordion p { color: var(--kit-muted); font-size: 11px; line-height: 1.6; margin: -2px 0 14px; padding-right: 18px; animation: kit-reveal .18s ease both; }
.switch-row { min-height: 65px; display: flex; align-items: center; justify-content: space-between; gap: 14px; border-top: 1px solid var(--kit-line-soft); cursor: pointer; }.switch-row > span { display: grid; gap: 3px; }.switch-row strong { font-size: 12px; font-weight: 580; }.switch-row small { color: var(--kit-dim); font-size: 10px; line-height: 1.4; }.kit-switch { flex: none; width: 44px; height: 26px; padding: 3px; border: 1px solid #44464d; border-radius: 99px; background: #292a2f; cursor: pointer; transition: background .2s ease,border .2s ease; }.kit-switch i { display: block; width: 18px; height: 18px; border-radius: 50%; background: #8b8d95; transition: transform .2s ease,background .2s ease; }.kit-switch.on { background: #747898; border-color: #9295b8; }.kit-switch.on i { transform: translateX(17px); background: #f2f2f6; }
.kit-field, .field-error-demo { display: grid; gap: 7px; margin-top: 15px; }.kit-field > span, .field-error-demo > span { font-size: 11px; font-weight: 560; }.field-control { min-width: 0; width: 100%; min-height: 44px; border: 1px solid #35363d; border-radius: 10px; color: var(--kit-text); background: var(--kit-field); padding: 0 12px; outline: none; font-size: 12px; transition: border-color .16s ease, box-shadow .16s ease; }.field-control::placeholder { color: #686a73; }.field-control:focus { border-color: #8c90b9; box-shadow: 0 0 0 3px #aeb1d61a; }.search-control { display: flex; gap: 9px; align-items: center; padding: 0 10px; color: var(--kit-dim); }.search-control input { min-width: 0; flex: 1; height: 40px; border: 0; outline: 0; color: var(--kit-text); background: transparent; font-size: 12px; }.search-control kbd { flex: none; padding: 2px 5px; border: 1px solid #36373d; border-radius: 5px; color: var(--kit-dim); font-size: 9px; font-family: inherit; }.date-control { display: flex; align-items: center; padding-right: 11px; color: var(--kit-muted); }.date-control input { flex: 1; color: var(--kit-muted); background: transparent; border: 0; outline: 0; font-size: 12px; }.date-control input::-webkit-calendar-picker-indicator { opacity: .02; position: absolute; inset: 0; width: 100%; height: 100%; cursor: pointer; }.date-control { position: relative; }.textarea-control { min-height: 86px; padding: 10px 12px; resize: vertical; line-height: 1.5; }.kit-field > small { color: var(--kit-dim); font-size: 10px; }.select-wrap { position: relative; }.select-wrap select { appearance: none; padding-right: 34px; }.select-wrap > svg { position: absolute; right: 11px; top: 14px; color: var(--kit-muted); pointer-events: none; }.field-error-demo { margin-top: 18px; }.error-control { border-color: #77464c; }.field-error-demo small { color: #e099a0; font-size: 10px; }
.field-group { border: 0; padding: 0; margin: 17px 0 0; }.field-group legend { color: var(--kit-text); font-size: 11px; font-weight: 560; margin-bottom: 9px; }.choice-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 8px; }.choice-tile { min-height: 76px; display: grid; align-content: center; gap: 3px; position: relative; padding: 10px 29px 10px 12px; border: 1px solid var(--kit-line); border-radius: 11px; background: #131417; cursor: pointer; }.choice-tile input { position: absolute; opacity: 0; inset: 0; cursor: pointer; }.choice-tile > span { font-size: 12px; font-weight: 590; }.choice-tile small { font-size: 10px; color: var(--kit-muted); }.choice-tile svg { position: absolute; right: 9px; top: 9px; color: var(--kit-accent); }.choice-tile.selected { border-color: #888bad; background: #22232d; box-shadow: inset 0 0 0 1px #888bad35; }.choice-tile:has(input:focus-visible) { outline: 2px solid var(--kit-accent); outline-offset: 2px; }
.check-row { min-height: 59px; display: flex; align-items: center; gap: 10px; border-top: 1px solid var(--kit-line-soft); cursor: pointer; }.check-row input { position: absolute; opacity: 0; }.fake-check { width: 19px; height: 19px; display: grid; place-items: center; border: 1px solid #555760; border-radius: 5px; color: transparent; background: #111215; flex: none; }.check-row input:checked + .fake-check { border-color: #898cae; color: #14151a; background: var(--kit-accent); }.check-row input:focus-visible + .fake-check { outline: 2px solid var(--kit-accent); outline-offset: 2px; }.check-row > span:last-child { display: grid; gap: 2px; }.check-row strong { font-size: 11px; font-weight: 560; }.check-row small { color: var(--kit-dim); font-size: 10px; }
.plan-card { padding: 17px; }.plan-top { display: flex; align-items: center; justify-content: space-between; }.plan-tag { display: inline-flex; align-items: center; gap: 7px; color: var(--kit-success); font-size: 10px; font-weight: 560; }.plan-tag .status-dot { background: var(--kit-success); width: 6px; height: 6px; }.plan-main { display: flex; flex-direction: column; gap: 15px; padding: 9px 0 16px; }.plan-main h3 { font-size: 18px; font-weight: 620; letter-spacing: -.03em; margin: 0; }.plan-main p { font-size: 11px; color: var(--kit-muted); margin: 4px 0 0; }.plan-price { display: flex; align-items: baseline; gap: 6px; }.plan-price strong { font-size: 22px; letter-spacing: -.04em; font-weight: 650; }.plan-price span { color: var(--kit-muted); font-size: 11px; }.plan-facts { display: grid; gap: 9px; border-top: 1px solid var(--kit-line-soft); padding: 14px 0; color: var(--kit-muted); font-size: 11px; }.plan-facts span { display: flex; align-items: center; gap: 8px; }.plan-facts svg { color: var(--kit-accent); }.plan-bottom { border-top: 1px solid var(--kit-line-soft); padding-top: 13px; display: flex; flex-direction: column; gap: 11px; color: var(--kit-dim); font-size: 10px; }.data-card { min-height: 190px; }.quiet-icon { width: 34px; height: 34px; display: grid; place-items: center; border-radius: 9px; color: var(--kit-muted); background: var(--kit-raised); }.metric-value { font-size: 32px; font-weight: 640; letter-spacing: -.05em; margin-top: 16px; }.metric-value span { color: var(--kit-muted); font-size: 13px; font-weight: 500; letter-spacing: 0; }.usage-track { height: 5px; margin-top: 12px; border-radius: 4px; background: #34353b; overflow: hidden; }.usage-track span { display: block; width: 61%; height: 100%; border-radius: inherit; background: #9295b8; }.metric-foot { display: flex; justify-content: space-between; margin-top: 8px; color: var(--kit-dim); font-size: 10px; }
.table-card { padding: 16px 0 0; overflow: hidden; }.table-card > .card-title-row { padding: 0 16px; }.table-card > .card-title-row .kit-button { min-height: 37px; font-size: 10px; }.table-scroll { width: 100%; overflow-x: auto; overscroll-behavior-inline: contain; scrollbar-width: thin; scrollbar-color: #464850 transparent; }.kit-table { border-collapse: collapse; width: 100%; min-width: 620px; text-align: left; }.kit-table th { height: 37px; border-top: 1px solid var(--kit-line-soft); border-bottom: 1px solid var(--kit-line-soft); color: var(--kit-dim); font-size: 10px; font-weight: 540; padding: 0 14px; white-space: nowrap; }.kit-table td { height: 62px; border-bottom: 1px solid var(--kit-line-soft); color: var(--kit-muted); font-size: 11px; padding: 8px 14px; white-space: nowrap; }.kit-table tr:last-child td { border-bottom: 0; }.table-person { display: flex; align-items: center; gap: 8px; }.table-person > i { width: 28px; height: 28px; display: grid; place-items: center; background: #272831; color: #c1c3df; font-size: 9px; font-style: normal; border-radius: 9px; }.table-person span { display: grid; gap: 1px; }.table-person strong { color: var(--kit-text); font-size: 11px; font-weight: 570; }.table-person small { color: var(--kit-dim); font-size: 9px; }.kit-table td.amount { color: var(--kit-text); font-weight: 590; }.table-status { display: inline-flex; align-items: center; gap: 5px; border-radius: 99px; padding: 4px 8px; font-size: 9px; }.table-status.complete { color: var(--kit-success); background: #1c2b25; }.table-status.pending { color: var(--kit-warning); background: #30291f; }.table-footer { display: flex; justify-content: space-between; align-items: center; min-height: 51px; padding: 0 12px 0 16px; border-top: 1px solid var(--kit-line-soft); color: var(--kit-dim); font-size: 10px; }.table-footer > div { display: flex; gap: 4px; }.table-footer .kit-icon-btn { width: 34px; height: 34px; border-color: var(--kit-line); }.table-footer button:disabled { opacity: .35; }
.menu-preview { display: grid; gap: 3px; margin: 0 auto 15px; max-width: 270px; padding: 11px; border: 1px solid var(--kit-line); border-radius: 14px; background: #101114; }.mini-menu-top { display: flex; align-items: center; gap: 8px; padding: 1px 4px 10px; color: var(--kit-text); font-size: 11px; }.mini-menu-close { margin-left: auto; color: var(--kit-dim); }.brand-mark { width: 29px; height: 29px; display: inline-grid; place-items: center; flex: none; color: var(--kit-accent); background: #252630; border: 1px solid #383944; border-radius: 9px; }.menu-preview > a { min-height: 38px; display: flex; align-items: center; gap: 9px; padding: 0 9px; border-radius: 8px; color: var(--kit-muted); text-decoration: none; font-size: 11px; }.menu-preview > a.active { color: var(--kit-text); background: #272831; }.menu-preview > a.active svg { color: var(--kit-accent); }.menu-preview > a span { margin-left: auto; color: var(--kit-dim); font-size: 10px; }.full-button { width: 100%; }.modal-mini { border: 1px solid var(--kit-line); border-radius: 12px; background: #121316; padding: 12px; margin-bottom: 15px; }.modal-mini-top { display: flex; align-items: center; justify-content: space-between; color: var(--kit-dim); }.modal-mini-title { display: flex; align-items: center; gap: 8px; color: var(--kit-text); font-size: 12px; font-weight: 590; }.modal-mini-icon { width: 25px; height: 25px; display: grid; place-items: center; border-radius: 7px; color: #15161a; background: var(--kit-accent); }.modal-mini p { color: var(--kit-muted); font-size: 10px; line-height: 1.5; margin: 11px 0; }.modal-mini-actions { display: grid; grid-template-columns: 1fr 1fr; gap: 7px; }.modal-mini-actions .kit-button { min-height: 35px; font-size: 10px; }
.kit-footer { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; padding: 22px 0 8px; margin-top: 38px; border-top: 1px solid var(--kit-line-soft); color: var(--kit-dim); font-size: 10px; }.kit-footer .brand-mark { width: 26px; height: 26px; }.kit-footer > span:last-child { margin-left: auto; }
.kit-overlay { position: fixed; inset: 0; z-index: 80; display: flex; align-items: stretch; background: #0009; backdrop-filter: blur(5px); }.kit-drawer { width: min(310px, 88vw); display: flex; flex-direction: column; padding: calc(18px + env(safe-area-inset-top)) 15px calc(16px + env(safe-area-inset-bottom)); background: #141518; border-right: 1px solid var(--kit-line); box-shadow: 24px 0 60px #0006; }.drawer-heading { display: flex; align-items: center; justify-content: space-between; margin-bottom: 33px; }.kit-brand { display: inline-flex; align-items: center; gap: 9px; color: var(--kit-text); font-size: 14px; font-weight: 620; text-decoration: none; }.kit-nav-label { color: var(--kit-dim); text-transform: uppercase; letter-spacing: .09em; font-size: 9px; font-weight: 620; padding: 0 10px; margin: 0 0 9px; }.kit-nav { display: grid; gap: 4px; }.kit-nav a { min-height: 46px; display: flex; align-items: center; gap: 11px; padding: 0 11px; border-radius: 10px; color: var(--kit-muted); text-decoration: none; font-size: 12px; }.kit-nav a:hover { background: #202126; color: var(--kit-text); }.kit-nav a.is-current { color: var(--kit-text); background: #252630; }.kit-nav a.is-current svg { color: var(--kit-accent); }.kit-sidebar-bottom, .drawer-user { display: flex; align-items: center; gap: 9px; margin-top: auto; border-top: 1px solid var(--kit-line-soft); padding: 16px 5px 0; }.kit-sidebar-bottom > span:nth-child(2), .drawer-user > span:nth-child(2) { display: grid; gap: 1px; flex: 1; }.kit-sidebar-bottom strong, .drawer-user strong { font-size: 11px; font-weight: 560; }.kit-sidebar-bottom small, .drawer-user small { color: var(--kit-dim); font-size: 10px; }.kit-sidebar-bottom > svg { color: var(--kit-dim); }.kit-avatar { width: 29px; height: 29px; flex: none; display: grid; place-items: center; border-radius: 50%; background: #30313b; color: #d7d8eb; font-size: 10px; font-weight: 600; }.kit-modal { align-self: flex-end; width: 100%; max-height: min(86dvh, 760px); overflow-y: auto; padding: 11px 18px calc(20px + env(safe-area-inset-bottom)); background: #17181b; border: 1px solid #393a41; border-bottom: 0; border-radius: 22px 22px 0 0; box-shadow: 0 -18px 70px #0008; }.modal-grabber { width: 34px; height: 4px; border-radius: 9px; background: #54555c; margin: 1px auto 15px; }.modal-header { display: flex; align-items: center; justify-content: space-between; gap: 12px; }.modal-header h2 { font-size: 18px; letter-spacing: -.025em; margin: 0; font-weight: 620; }.kit-modal > p { color: var(--kit-muted); font-size: 12px; line-height: 1.65; margin: 10px 0 18px; }.modal-actions { display: grid; grid-template-columns: 1fr 1.2fr; gap: 8px; margin-top: 20px; }.modal-actions .kit-button { min-height: 48px; }.kit-overlay-enter-active, .kit-overlay-leave-active { transition: opacity .2s ease; }.kit-overlay-enter-active .kit-drawer, .kit-overlay-leave-active .kit-drawer, .kit-overlay-enter-active .kit-modal, .kit-overlay-leave-active .kit-modal { transition: transform .24s cubic-bezier(.2,.8,.2,1); }.kit-overlay-enter-from, .kit-overlay-leave-to { opacity: 0; }.kit-overlay-enter-from .kit-drawer, .kit-overlay-leave-to .kit-drawer { transform: translateX(-18px); }.kit-overlay-enter-from .kit-modal, .kit-overlay-leave-to .kit-modal { transform: translateY(24px); }
@keyframes kit-reveal { from { opacity: .55; transform: translateY(-3px); } to { opacity: 1; transform: translateY(0); } }
@media (min-width: 700px) { .kit-app { display: grid; grid-template-columns: 218px minmax(0,1fr); }.kit-sidebar { display: flex; position: sticky; top: 0; height: 100dvh; flex-direction: column; padding: 22px 13px 15px; border-right: 1px solid var(--kit-line-soft); background: #101113; }.kit-sidebar .kit-brand { padding: 0 8px; margin-bottom: 34px; }.kit-topbar { padding-inline: 28px; }.mobile-menu-trigger { display: none; }.kit-content { padding: 0 28px 50px; }.kit-page-intro { padding: 48px 0 34px; }.kit-page-intro h1 { font-size: 39px; }.mobile-break { display: none; }.section-heading > p { display: block; }.foundation-grid { grid-template-columns: 1fr 1fr; }.component-grid { grid-template-columns: repeat(2,minmax(0,1fr)); }.kit-card { padding: 20px; }.spacing-card { padding: 20px; }.token-grid { grid-template-columns: repeat(4,minmax(0,1fr)); gap: 18px; }.plan-main { flex-direction: row; justify-content: space-between; align-items: start; }.plan-price { flex-direction: column; align-items: end; gap: 1px; }.plan-bottom { flex-direction: row; justify-content: space-between; align-items: center; }.kit-modal { align-self: center; width: min(480px,calc(100vw - 40px)); max-height: min(80dvh,760px); padding: 22px; border: 1px solid #393a41; border-radius: 18px; }.modal-grabber { display: none; }.modal-overlay { align-items: center; justify-content: center; }.modal-actions { grid-template-columns: 1fr 1fr; }.kit-top-actions .kit-avatar { display: grid; }.kit-topbar { height: 66px; }.kit-content { max-width: 1240px; } }
@media (min-width: 1120px) { .kit-app { grid-template-columns: 236px minmax(0,1fr); }.kit-sidebar { padding-inline: 16px; }.kit-topbar { padding-inline: 38px; }.kit-content { padding-inline: 38px; }.foundation-grid { grid-template-columns: .95fr 1.05fr; }.kit-card { border-radius: 18px; }.kit-section { padding-top: 43px; }.kit-page-intro { padding-top: 56px; }.kit-page-intro h1 { font-size: 44px; }.section-heading h2 { font-size: 24px; } }
@media (max-width: 370px) { .kit-content { padding-inline: 14px; }.kit-topbar { padding-inline: 13px; gap: 10px; }.kit-page-intro h1 { font-size: 30px; }.kit-card { padding: 14px; }.swatch-row { grid-template-columns: 25px minmax(0,1fr) auto; gap: 7px; }.swatch-row code { font-size: 9px; }.type-scale > div { grid-template-columns: 78px minmax(0,1fr); }.demo-h1 { font-size: 17px; }.token-grid { gap: 16px 8px; } }
@media (prefers-reduced-motion: reduce) { .admin-kit *, .admin-kit *::before, .admin-kit *::after { scroll-behavior: auto !important; animation-duration: .01ms !important; animation-iteration-count: 1 !important; transition-duration: .01ms !important; } }
/* Liquid glass: layered graphite, soft refraction and a clear edge highlight. */
.admin-kit {
  --kit-bg: #090a0c;
  --kit-surface: rgba(31, 32, 36, .66);
  --kit-raised: rgba(48, 49, 55, .72);
  --kit-field: rgba(14, 15, 18, .72);
  --kit-line: rgba(220, 222, 238, .15);
  --kit-line-soft: rgba(220, 222, 238, .09);
  background:
    radial-gradient(ellipse at 76% 4%, rgba(121, 124, 158, .13), transparent 31rem),
    radial-gradient(ellipse at 0% 46%, rgba(82, 84, 103, .08), transparent 28rem),
    var(--kit-bg);
  font-size: 15px;
}
.admin-kit svg { color: #f2f2f5; }
.admin-kit .kit-button.primary svg,
.admin-kit .kit-button.danger svg,
.admin-kit .fake-check svg,
.admin-kit .modal-mini-icon svg { color: currentColor; }
.kit-topbar {
  height: 66px;
  border-bottom-color: rgba(235, 237, 255, .13);
  background: rgba(15, 16, 19, .72);
  box-shadow: inset 0 1px 0 rgba(255,255,255,.08), 0 8px 26px rgba(0,0,0,.18);
  backdrop-filter: blur(24px) saturate(145%);
  -webkit-backdrop-filter: blur(24px) saturate(145%);
}
.kit-icon-btn { width: 44px; height: 44px; }
.kit-content { padding-inline: 20px; }
.kit-page-intro { padding: 42px 0 34px; }
.kit-page-intro h1 { font-size: clamp(37px, 9vw, 48px); letter-spacing: -.052em; font-weight: 700; }
.kit-page-intro > p { max-width: 640px; font-size: 17px; line-height: 1.6; }
.intro-meta { font-size: 12px; gap: 10px 20px; }
.kit-section { padding-top: 40px; }
.section-heading { margin-bottom: 19px; }
.section-heading h2 { font-size: 27px; letter-spacing: -.04em; font-weight: 680; }
.section-index { font-size: 11px; }
.kit-card {
  position: relative;
  overflow: hidden;
  border-color: rgba(224, 226, 244, .16);
  border-radius: 21px;
  background: linear-gradient(145deg, rgba(43,44,50,.78), rgba(24,25,29,.72) 50%, rgba(30,31,36,.70));
  box-shadow: inset 0 1px 0 rgba(255,255,255,.13), inset 1px 0 0 rgba(255,255,255,.035), 0 18px 40px rgba(0,0,0,.24);
  backdrop-filter: blur(22px) saturate(135%);
  -webkit-backdrop-filter: blur(22px) saturate(135%);
}
.kit-card::before {
  content: '';
  position: absolute;
  inset: 0 0 auto;
  height: 1px;
  pointer-events: none;
  background: linear-gradient(90deg, transparent 2%, rgba(255,255,255,.22) 24%, rgba(255,255,255,.08) 70%, transparent 98%);
}
.kit-card::after {
  content: '';
  position: absolute;
  inset: 0;
  z-index: 0;
  pointer-events: none;
  background:
    radial-gradient(ellipse at 4% 0%, rgba(255,255,255,.085), transparent 43%),
    radial-gradient(ellipse at 100% 100%, rgba(151,154,196,.055), transparent 48%);
}
.kit-card > * { position: relative; z-index: 1; }
.card-title-row h3 { font-size: 18px; font-weight: 660; letter-spacing: -.025em; }
.card-title-row p { font-size: 13px; }
.component-count { font-size: 11px; border-color: rgba(230,232,249,.12); background: rgba(255,255,255,.055); }
.swatch-row { min-height: 58px; }
.swatch-row strong { font-size: 14px; font-weight: 620; }
.swatch-row small, .type-scale > div > span, .type-foot { font-size: 11px; }
.swatch-row code { font-size: 11px; }
.type-scale { gap: 14px; }
.type-scale > div { grid-template-columns: 100px minmax(0,1fr); padding-bottom: 11px; }
.demo-h1 { font-size: 23px; font-weight: 700; }.demo-h2 { font-size: 20px; font-weight: 680; }.demo-h3 { font-size: 18px; font-weight: 660; }.demo-h4 { font-size: 16px; font-weight: 640; }.demo-h5 { font-size: 15px; font-weight: 620; }.demo-h6 { font-size: 14px; font-weight: 620; }
.body-example { font-size: 15px; }
.token-measure > span { font-size: 13px; }.token-measure > small { font-size: 11px; }
.kit-button { min-height: 48px; border-radius: 13px; font-size: 14px; font-weight: 620; }
.button-sample { grid-template-columns: minmax(0,1fr) 90px; gap: 11px; }.button-sample > span, .button-states > span { font-size: 11px; }
.segmented { border-color: rgba(230,232,248,.16); background: rgba(13,14,17,.66); border-radius: 14px; padding: 5px; backdrop-filter: blur(14px); }
.segmented button { min-height: 44px; font-size: 14px; }.segmented button[aria-selected="true"] { background: linear-gradient(145deg, rgba(76,78,96,.78), rgba(40,41,50,.86)); border-color: rgba(219,221,244,.2); box-shadow: inset 0 1px 0 rgba(255,255,255,.12), 0 4px 12px #0003; }
.tab-preview { background: rgba(18,19,23,.52); border-color: rgba(220,222,240,.12); backdrop-filter: blur(12px); }.tab-preview strong { font-size: 14px; }.tab-preview p { font-size: 12px; }
.kit-accordion summary { min-height: 54px; font-size: 14px; }.kit-accordion p { font-size: 13px; }
.switch-row { min-height: 73px; }.switch-row strong { font-size: 14px; }.switch-row small { font-size: 12px; }
.kit-switch { width: 48px; height: 28px; background: rgba(66,67,75,.8); border-color: rgba(255,255,255,.16); box-shadow: inset 0 1px 2px rgba(0,0,0,.3); }.kit-switch i { width: 20px; height: 20px; background: #b7b8c1; }.kit-switch.on { background: rgba(138,141,181,.8); border-color: rgba(205,207,237,.6); box-shadow: inset 0 1px 0 rgba(255,255,255,.18); }.kit-switch.on i { transform: translateX(19px); }
.kit-field > span, .field-error-demo > span, .field-group legend { font-size: 13px; font-weight: 620; }
.field-control { min-height: 49px; border-color: rgba(221,223,240,.16); border-radius: 12px; background: linear-gradient(145deg, rgba(17,18,21,.82), rgba(26,27,32,.72)); box-shadow: inset 0 1px 0 rgba(255,255,255,.045); font-size: 14px; }
.search-control input { height: 45px; font-size: 14px; }.search-control kbd { font-size: 10px; }
.date-control input { font-size: 14px; }.select-wrap > svg { top: 16px; }
.kit-field > small, .field-error-demo small { font-size: 11px; }
.choice-tile { min-height: 86px; border-color: rgba(221,223,240,.14); border-radius: 14px; background: rgba(15,16,19,.62); box-shadow: inset 0 1px 0 rgba(255,255,255,.045); }.choice-tile > span { font-size: 14px; font-weight: 640; }.choice-tile small { font-size: 12px; }.choice-tile.selected { border-color: rgba(190,193,231,.7); background: linear-gradient(145deg, rgba(92,94,119,.45), rgba(40,41,51,.72)); box-shadow: inset 0 1px 0 rgba(255,255,255,.14), 0 0 0 1px rgba(174,177,214,.13); }
.check-row { min-height: 66px; }.check-row strong { font-size: 13px; font-weight: 620; }.check-row small { font-size: 11px; }.fake-check { width: 21px; height: 21px; border-color: rgba(226,228,244,.3); border-radius: 6px; background: rgba(13,14,17,.72); }
.plan-card, .data-card { background: linear-gradient(145deg, rgba(42,43,49,.82), rgba(22,23,27,.78) 60%, rgba(36,37,43,.72)); }
.plan-tag { font-size: 12px; }.plan-main h3 { font-size: 21px; font-weight: 680; }.plan-main p { font-size: 13px; }.plan-price strong { font-size: 28px; }.plan-price span { font-size: 13px; }.plan-facts { font-size: 13px; }.plan-bottom { font-size: 11px; }
.metric-value { font-size: 38px; }.metric-value span { font-size: 15px; }.metric-foot { font-size: 12px; }
.table-card { background: linear-gradient(145deg, rgba(39,40,46,.8), rgba(22,23,27,.76)); }.kit-table th { font-size: 11px; }.kit-table td { font-size: 13px; }.table-person strong { font-size: 13px; }.table-person small { font-size: 11px; }.table-status { font-size: 11px; }.table-footer { font-size: 12px; }
.menu-preview, .modal-mini { border-color: rgba(224,226,242,.15); background: rgba(12,13,16,.72); box-shadow: inset 0 1px 0 rgba(255,255,255,.06), 0 9px 24px #0002; backdrop-filter: blur(16px); }.menu-preview > a { min-height: 44px; font-size: 13px; }.mini-menu-top { font-size: 13px; }.modal-mini-title { font-size: 14px; }.modal-mini p { font-size: 12px; }
.kit-footer { font-size: 11px; }
.kit-sidebar { background: rgba(15,16,19,.74); box-shadow: inset -1px 0 0 rgba(255,255,255,.025); backdrop-filter: blur(22px); }.kit-nav a { min-height: 48px; font-size: 14px; }.kit-nav-label { font-size: 10px; }.kit-sidebar-bottom strong, .drawer-user strong { font-size: 13px; }.kit-sidebar-bottom small, .drawer-user small { font-size: 11px; }
.kit-drawer { background: linear-gradient(145deg, rgba(32,33,39,.96), rgba(17,18,21,.97)); border-right-color: rgba(236,238,255,.17); box-shadow: 24px 0 70px #0008, inset -1px 0 0 rgba(255,255,255,.08); backdrop-filter: blur(30px) saturate(150%); }.kit-overlay { background: rgba(0,0,0,.62); backdrop-filter: blur(9px); }
.kit-modal { border-color: rgba(236,238,255,.2); background: linear-gradient(150deg, rgba(40,41,47,.97), rgba(20,21,24,.98) 60%); box-shadow: inset 0 1px 0 rgba(255,255,255,.15), 0 -18px 70px #0009; backdrop-filter: blur(30px) saturate(145%); }.modal-header h2 { font-size: 22px; }.kit-modal > p { font-size: 15px; }
@media (min-width: 700px) { .kit-page-intro h1 { font-size: 54px; }.kit-page-intro > p { font-size: 18px; }.section-heading h2 { font-size: 30px; }.kit-card { border-radius: 23px; } }
@media (max-width: 370px) { .kit-content { padding-inline: 14px; }.kit-page-intro h1 { font-size: 35px; }.section-heading h2 { font-size: 25px; }.kit-card { padding: 15px; }.type-scale > div { grid-template-columns: 84px minmax(0,1fr); }.demo-h1 { font-size: 20px; } }
@media (max-width: 699px) {
  .admin-kit {
    background: radial-gradient(ellipse at 50% 0%, rgba(100,102,128,.075), transparent 28rem), #090a0c;
  }
  .admin-kit svg { filter: none; }
  .kit-topbar {
    background: rgba(15,16,19,.94);
    box-shadow: inset 0 1px 0 rgba(255,255,255,.06), 0 4px 12px rgba(0,0,0,.16);
    backdrop-filter: blur(8px);
    -webkit-backdrop-filter: blur(8px);
  }
  .kit-card {
    background: linear-gradient(145deg, rgba(40,41,46,.94), rgba(26,27,31,.95) 52%, rgba(34,35,40,.93));
    box-shadow: inset 0 1px 0 rgba(255,255,255,.10), inset 1px 0 0 rgba(255,255,255,.025), 0 8px 18px rgba(0,0,0,.17);
    backdrop-filter: none;
    -webkit-backdrop-filter: none;
  }
  .kit-card::after { display: none; }
  .segmented, .tab-preview, .menu-preview, .modal-mini, .kit-sidebar { backdrop-filter: none; -webkit-backdrop-filter: none; }
  .kit-sidebar { background: #101114; }
  .kit-drawer { backdrop-filter: blur(12px); -webkit-backdrop-filter: blur(12px); }
  .kit-overlay { backdrop-filter: blur(4px); }
  .kit-modal { backdrop-filter: blur(14px); }
}
/* Shared interaction motion: quick feedback, no ambient or looping movement. */
.admin-kit {
  --kit-fast: 140ms;
  --kit-motion: 190ms;
  --kit-ease: cubic-bezier(.2,.7,.2,1);
}
.admin-kit :is(button, a, summary, input, textarea, select, .choice-tile, .check-row, .kit-card) {
  -webkit-tap-highlight-color: transparent;
}
.kit-button, .kit-icon-btn, .kit-nav a, .menu-preview > a, .segmented button,
.choice-tile, .fake-check, .kit-switch, .field-control, .check-row,
.table-footer .kit-icon-btn, .kit-card, .plan-tag, .kit-accordion summary svg {
  transition-duration: var(--kit-motion);
  transition-timing-function: var(--kit-ease);
}
.kit-button { transition-property: transform, background-color, background-image, border-color, color, box-shadow; }
.kit-icon-btn, .kit-nav a, .menu-preview > a, .segmented button {
  transition-property: transform, background-color, border-color, color, box-shadow;
}
.kit-button:active:not(:disabled), .kit-icon-btn:active, .segmented button:active,
.kit-nav a:active, .menu-preview > a:active { transform: scale(.975); }
.kit-icon-btn:active svg { transform: scale(.9); }
.kit-icon-btn svg, .kit-button svg { transition: transform var(--kit-fast) var(--kit-ease); }
.field-control { transition-property: border-color, box-shadow, background-color; }
.field-control:focus { box-shadow: 0 0 0 3px rgba(174,177,214,.15); }
.choice-tile { transition-property: transform, border-color, background-color, box-shadow; }
.choice-tile:active { transform: scale(.985); }
.fake-check { transition-property: background-color, border-color, color, transform; }
.check-row:active .fake-check { transform: scale(.9); }
.kit-switch { transition-property: background-color, border-color, box-shadow; }
.kit-switch i { transition: transform var(--kit-motion) var(--kit-ease), background-color var(--kit-motion) var(--kit-ease); }
.kit-card { transition-property: border-color, box-shadow, transform; }
.kit-accordion summary { -webkit-tap-highlight-color: transparent; }
.kit-accordion summary svg { transition-property: transform, color; }
.kit-accordion p { animation: kit-content-in var(--kit-motion) var(--kit-ease) both; }
.kit-table tbody tr { transition: background-color var(--kit-fast) ease; }
.kit-table tbody tr:active { background: rgba(255,255,255,.035); }
.plan-tag .status-dot { transition: box-shadow var(--kit-motion) var(--kit-ease); }
.kit-overlay-enter-active, .kit-overlay-leave-active { transition: opacity 180ms var(--kit-ease); }
.kit-overlay-enter-active .kit-drawer, .kit-overlay-leave-active .kit-drawer,
.kit-overlay-enter-active .kit-modal, .kit-overlay-leave-active .kit-modal {
  transition: transform 220ms var(--kit-ease);
}
@media (hover: hover) and (pointer: fine) {
  .kit-card:hover { border-color: rgba(224,226,244,.23); box-shadow: inset 0 1px 0 rgba(255,255,255,.13), 0 14px 30px rgba(0,0,0,.21); }
  .kit-button:hover:not(:disabled), .kit-icon-btn:hover, .kit-nav a:hover,
  .menu-preview > a:hover, .segmented button:hover { transform: translateY(-1px); }
  .kit-table tbody tr:hover { background: rgba(255,255,255,.035); }
  .plan-tag:hover .status-dot { box-shadow: 0 0 0 4px rgba(135,185,162,.12); }
}
@keyframes kit-content-in {
  from { opacity: .65; transform: translateY(-3px); }
  to { opacity: 1; transform: translateY(0); }
}
@media (prefers-reduced-motion: reduce) {
  .admin-kit *, .admin-kit *::before, .admin-kit *::after {
    scroll-behavior: auto !important;
    animation-duration: .01ms !important;
    animation-iteration-count: 1 !important;
    transition-duration: .01ms !important;
  }
}
.kit-nav a.is-current svg, .menu-preview > a.active svg { color: #f2f2f5; }
.state-demo-card { display: grid; gap: 16px; }
.state-demo-card .card-title-row { margin-bottom: 0; }
.state-switcher { grid-template-columns: repeat(4, minmax(0, 1fr)); }
.state-switcher button { padding-inline: 5px; }
.state-panel { min-height: 186px; display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 10px; padding: 22px; text-align: center; border: 1px dashed rgba(224,226,244,.18); border-radius: 16px; background: rgba(12,13,16,.36); }
.state-panel strong { font-size: 15px; font-weight: 650; }
.state-panel p { max-width: 380px; margin: 0 0 5px; color: var(--kit-muted); font-size: 13px; line-height: 1.55; }
.state-icon { display: grid; place-items: center; width: 42px; height: 42px; margin-bottom: 2px; color: var(--kit-muted); border: 1px solid var(--kit-line); border-radius: 13px; background: rgba(255,255,255,.035); }
.error-panel .state-icon, .error-panel > strong { color: #e3a3aa; }
.skeleton-panel { align-items: stretch; text-align: left; }
.skeleton-mark, .skeleton-copy i, .skeleton-line { display: block; border-radius: 8px; background: linear-gradient(90deg, rgba(255,255,255,.045), rgba(255,255,255,.105), rgba(255,255,255,.045)); background-size: 220% 100%; animation: skeleton-shimmer 1.5s ease-in-out infinite; }
.skeleton-mark { width: 42px; height: 42px; border-radius: 13px; }
.skeleton-copy { display: grid; gap: 7px; margin: 4px 0 8px; }
.skeleton-copy i { width: min(250px, 70%); height: 11px; }.skeleton-copy i + i { width: min(180px, 52%); height: 9px; }.skeleton-line { height: 10px; }.skeleton-line.short { width: 72%; }
.inline-alert { min-height: 64px; display: flex; align-items: center; gap: 11px; padding: 12px 13px; border: 1px solid var(--kit-line); border-radius: 13px; background: rgba(16,17,20,.54); }
.inline-alert > svg { flex: none; }.inline-alert > span { flex: 1; min-width: 0; display: grid; gap: 2px; }.inline-alert strong { font-size: 13px; font-weight: 630; }.inline-alert small { color: var(--kit-muted); font-size: 11px; line-height: 1.4; }.success-alert > svg { color: var(--kit-success); }.warning-alert > svg { color: var(--kit-warning); }.danger-alert > svg { color: var(--kit-danger); }.success-alert { border-color: rgba(135,185,162,.2); }.warning-alert { border-color: rgba(209,170,118,.22); }.danger-alert { border-color: rgba(217,130,139,.22); }
.state-demo-card > .inline-alert { margin-top: 0; }
.alert-stack { display: grid; gap: 9px; }.alert-stack .inline-alert { align-items: flex-start; }
.status-pills { display: flex; flex-wrap: wrap; gap: 8px; }
.status-pill { min-height: 30px; display: inline-flex; align-items: center; gap: 7px; padding: 0 10px; border: 1px solid var(--kit-line); border-radius: 99px; color: var(--kit-muted); background: rgba(12,13,16,.42); font-size: 11px; font-weight: 570; }
.status-pill i, .client-status i { width: 7px; height: 7px; flex: none; border-radius: 50%; background: currentColor; }.status-active { color: var(--kit-success); }.status-pending { color: var(--kit-warning); }.status-disabled { color: var(--kit-muted); }.status-failed { color: var(--kit-danger); }
.toast-demo-region { display: grid; gap: 10px; margin-top: 17px; }.demo-toast { display: flex; align-items: center; gap: 10px; padding: 10px 11px; border: 1px solid rgba(135,185,162,.24); border-radius: 12px; background: rgba(30,43,37,.86); }.demo-toast > svg { flex: none; color: var(--kit-success); }.demo-toast > span { display: grid; flex: 1; gap: 1px; }.demo-toast strong { font-size: 12px; }.demo-toast small { color: var(--kit-muted); font-size: 10px; }.toast-demo-enter-active, .toast-demo-leave-active { transition: opacity .18s ease, transform .18s ease; }.toast-demo-enter-from, .toast-demo-leave-to { opacity: 0; transform: translateY(5px); }
.confirmation-preview { display: grid; grid-template-columns: 38px minmax(0,1fr); align-items: start; gap: 10px; }.danger-symbol { width: 36px; height: 36px; display: grid; place-items: center; color: var(--kit-danger); border: 1px solid rgba(217,130,139,.23); border-radius: 11px; background: var(--kit-danger-bg); }.confirmation-preview > div { min-width: 0; }.confirmation-preview strong { font-size: 14px; font-weight: 640; }.confirmation-preview p { margin: 4px 0 0; color: var(--kit-muted); font-size: 12px; line-height: 1.55; }.confirmation-preview > .kit-button { grid-column: 1 / -1; justify-self: start; margin-top: 5px; }
.client-list-card > .card-title-row { margin-bottom: 14px; }.client-filters { display: grid; gap: 11px; padding-bottom: 14px; border-bottom: 1px solid var(--kit-line-soft); }.client-filters > .search-control { min-height: 48px; }.clear-search { width: 34px; height: 34px; flex: none; display: grid; place-items: center; border: 0; border-radius: 8px; color: var(--kit-muted); background: transparent; }.filter-line { display: grid; gap: 10px; }.filter-chips { display: flex; gap: 5px; padding: 4px; overflow-x: auto; border: 1px solid var(--kit-line); border-radius: 11px; background: rgba(12,13,16,.48); scrollbar-width: none; }.filter-chips button { min-height: 37px; flex: 1 0 auto; padding: 0 10px; border: 1px solid transparent; border-radius: 8px; color: var(--kit-muted); background: transparent; white-space: nowrap; font-size: 11px; }.filter-chips button[aria-pressed="true"] { color: var(--kit-text); border-color: rgba(219,221,244,.19); background: rgba(76,78,96,.55); }.sort-select { height: 42px; display: flex; align-items: center; gap: 8px; padding: 0 10px; border: 1px solid var(--kit-line); border-radius: 10px; color: var(--kit-dim); background: rgba(12,13,16,.4); }.sort-select span { font-size: 10px; }.sort-select select { min-width: 0; flex: 1; appearance: none; border: 0; outline: 0; color: var(--kit-text); background: transparent; font: inherit; font-size: 11px; }.sort-select svg { flex: none; color: var(--kit-muted); }.client-list { display: grid; }.client-row { min-height: 69px; display: flex; align-items: center; gap: 10px; border-bottom: 1px solid var(--kit-line-soft); }.client-avatar { width: 36px; height: 36px; flex: none; display: grid; place-items: center; border: 1px solid rgba(224,226,244,.12); border-radius: 12px; color: #d6d7ec; background: #292a34; font-size: 11px; font-weight: 650; }.client-identity { min-width: 0; flex: 1; display: grid; gap: 2px; }.client-identity strong { overflow: hidden; color: var(--kit-text); font-size: 12px; font-weight: 610; text-overflow: ellipsis; white-space: nowrap; }.client-identity small { overflow: hidden; color: var(--kit-dim); font-size: 10px; text-overflow: ellipsis; white-space: nowrap; }.client-status { display: inline-flex; align-items: center; gap: 6px; color: var(--kit-muted); font-size: 10px; white-space: nowrap; }.client-status.is-active { color: var(--kit-success); }.client-status.is-paused { color: var(--kit-warning); }.client-row .client-more { width: 34px; height: 38px; margin-left: -3px; }.pagination { min-height: 53px; display: flex; align-items: center; justify-content: space-between; gap: 10px; color: var(--kit-dim); font-size: 11px; }.pagination > div { display: flex; gap: 5px; }.pagination .kit-icon-btn { width: 38px; height: 38px; border-color: var(--kit-line); }.pagination button:disabled { opacity: .35; }.list-empty { min-height: 132px; display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 9px; color: var(--kit-muted); border-bottom: 1px solid var(--kit-line-soft); text-align: center; font-size: 12px; }.list-empty > svg { color: var(--kit-dim); }.kit-text-button { min-height: 36px; border: 0; color: var(--kit-accent); background: transparent; font-size: 12px; font-weight: 590; }
.confirm-modal .modal-header h2 { color: #f0dadd; }
@keyframes skeleton-shimmer { 0%,100% { background-position: 100% 0; } 50% { background-position: 0 0; } }
@media (min-width: 700px) { .state-demo-card { grid-column: 1 / -1; }.filter-line { grid-template-columns: minmax(0,1fr) 210px; align-items: center; }.confirmation-preview { grid-template-columns: 40px minmax(0,1fr) auto; align-items: center; }.confirmation-preview > .kit-button { grid-column: auto; margin: 0; }.client-row { min-height: 74px; }.client-identity strong { font-size: 13px; }.client-status { font-size: 11px; } }
@media (max-width: 390px) { .state-switcher button { font-size: 12px; }.client-status { font-size: 0; gap: 0; }.client-status i { width: 8px; height: 8px; }.client-row { gap: 8px; }.client-row .client-more { width: 32px; } }
@media (prefers-reduced-motion: reduce) { .skeleton-mark, .skeleton-copy i, .skeleton-line { animation: none; } }
/* Slightly darker glass surfaces keep the graphite background calm and readable. */
.admin-kit {
  --kit-bg: var(--admin-kit-bg);
  --kit-surface: var(--admin-kit-surface);
  --kit-raised: var(--admin-kit-raised);
  --kit-field: var(--admin-kit-field);
  --kit-line: var(--admin-kit-line);
  --kit-line-soft: var(--admin-kit-line-soft);
  --kit-text: var(--admin-kit-text);
  --kit-muted: var(--admin-kit-muted);
  --kit-dim: var(--admin-kit-dim);
  --kit-accent: var(--admin-kit-accent);
  --kit-accent-bg: var(--admin-kit-accent-bg);
  --kit-danger: var(--admin-kit-danger);
  --kit-danger-bg: var(--admin-kit-danger-bg);
  --kit-success: var(--admin-kit-success);
  --kit-warning: var(--admin-kit-warning);
  --kit-motion: var(--admin-kit-motion);
  --kit-fast: var(--admin-kit-motion-fast);
  --kit-ease: var(--admin-kit-ease);
}
.admin-kit .kit-card {
  background: var(--admin-kit-card);
  box-shadow: var(--admin-kit-shadow);
}
.admin-kit .kit-card::after {
  background:
    radial-gradient(ellipse at 4% 0%, rgba(255,255,255,.045), transparent 43%),
    radial-gradient(ellipse at 100% 100%, rgba(151,154,196,.03), transparent 48%);
}
.admin-kit .plan-card, .admin-kit .data-card {
  background: var(--admin-kit-card-raised);
}
.admin-kit .table-card {
  background: linear-gradient(145deg, rgba(31,32,37,.94), rgba(18,19,23,.95));
}
.workflow-grid > .kit-card { align-self: start; }
.settings-preview { display: grid; gap: 0; border: 1px solid var(--kit-line); border-radius: 14px; overflow: hidden; background: rgba(10,11,13,.35); }
.preview-label, .record-section-label { padding: 12px 13px 8px; color: var(--kit-dim); font-size: 10px; font-weight: 650; letter-spacing: .08em; text-transform: uppercase; }
.settings-preview > div:not(.savebar-demo) { display: grid; gap: 3px; padding: 11px 13px; border-top: 1px solid var(--kit-line-soft); }
.settings-preview > div > strong { font-size: 12px; font-weight: 600; }.settings-preview > div > span { color: var(--kit-muted); font-size: 11px; }
.savebar-demo { display: grid; gap: 10px; padding: 12px; border-top: 1px solid var(--kit-line); background: rgba(39,40,46,.88); }.savebar-demo > span { color: var(--kit-muted); font-size: 11px; }.savebar-demo > div { display: grid; grid-template-columns: 1fr 1fr; gap: 8px; }.savebar-demo .kit-button { min-height: 42px; font-size: 12px; }.savebar-demo.is-saved { background: rgba(26,39,33,.75); }.savebar-demo.is-saved > span { color: var(--kit-success); }
.record-preview { min-height: 66px; display: flex; align-items: center; gap: 10px; padding: 10px; border: 1px solid var(--kit-line); border-radius: 13px; background: rgba(10,11,13,.32); }.record-preview .kit-button { min-height: 40px; padding-inline: 11px; font-size: 12px; }.record-preview .client-avatar { width: 40px; height: 40px; }.pattern-note { margin: 11px 0 0; color: var(--kit-dim); font-size: 11px; line-height: 1.5; }.action-record { margin-bottom: 12px; }.action-record .kit-icon-btn { border-color: var(--kit-line); background: rgba(255,255,255,.035); }
.bulk-list { display: grid; }.bulk-row { min-height: 58px; display: flex; align-items: center; gap: 10px; border-top: 1px solid var(--kit-line-soft); cursor: pointer; }.bulk-row input { position: absolute; opacity: 0; }.bulk-row .fake-check { width: 22px; height: 22px; }.bulk-row input:checked + .fake-check { border-color: #999dc4; color: #15161a; background: var(--kit-accent); }.bulk-row input:focus-visible + .fake-check { outline: 2px solid var(--kit-accent); outline-offset: 2px; }.bulk-row > span:last-child { display: grid; gap: 2px; }.bulk-row strong { font-size: 12px; font-weight: 600; }.bulk-row small { color: var(--kit-dim); font-size: 10px; }.bulk-toolbar { display: flex; align-items: center; justify-content: space-between; gap: 9px; margin-top: 12px; padding: 9px; border: 1px solid rgba(217,130,139,.2); border-radius: 12px; background: rgba(50,33,38,.55); }.bulk-toolbar > span { font-size: 11px; color: var(--kit-muted); }.bulk-toolbar .kit-button { min-height: 40px; padding-inline: 10px; font-size: 11px; }
.upload-dropzone { min-height: 190px; display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 8px; padding: 18px; border: 1px dashed rgba(224,226,244,.24); border-radius: 15px; background: rgba(10,11,13,.32); text-align: center; cursor: pointer; transition: background .18s ease, border-color .18s ease; }.upload-dropzone:hover { border-color: rgba(190,193,231,.56); background: rgba(174,177,214,.045); }.upload-dropzone input { position: absolute; width: 1px; height: 1px; opacity: 0; }.upload-dropzone input:focus-visible + .upload-icon { outline: 2px solid var(--kit-accent); outline-offset: 3px; }.upload-icon { width: 42px; height: 42px; display: grid; place-items: center; color: var(--kit-accent); border: 1px solid rgba(174,177,214,.22); border-radius: 13px; background: rgba(174,177,214,.08); }.upload-dropzone strong { font-size: 13px; font-weight: 630; }.upload-dropzone small { color: var(--kit-dim); font-size: 11px; }.upload-dropzone .kit-button { min-height: 37px; margin-top: 4px; font-size: 11px; pointer-events: none; }.upload-file-state { min-height: 74px; display: flex; align-items: center; gap: 10px; padding: 12px; border: 1px solid var(--kit-line); border-radius: 13px; background: rgba(10,11,13,.34); }.upload-file-state .upload-icon { width: 38px; height: 38px; flex: none; }.upload-file-copy { min-width: 0; flex: 1; display: grid; gap: 4px; }.upload-file-copy strong { overflow: hidden; font-size: 12px; font-weight: 600; text-overflow: ellipsis; white-space: nowrap; }.upload-file-copy small { color: var(--kit-muted); font-size: 10px; }.upload-file-copy > i { height: 4px; overflow: hidden; border-radius: 4px; background: #33343a; }.upload-file-copy > i > b { display: block; width: 68%; height: 100%; border-radius: inherit; background: var(--kit-accent); animation: upload-progress 1.05s ease-in-out infinite alternate; }.upload-file-copy > i > b.complete { width: 100%; animation: none; background: var(--kit-success); }.upload-error { border-color: rgba(217,130,139,.35); background: rgba(50,33,38,.55); }.upload-error .upload-file-copy small { color: #e3a3aa; }.upload-done .upload-icon { color: var(--kit-success); border-color: rgba(135,185,162,.3); }.upload-error .upload-icon { color: var(--kit-danger); border-color: rgba(217,130,139,.3); }
.detail-overlay { justify-content: flex-end; align-items: stretch; padding: 0; }.record-drawer { width: min(100%, 490px); height: 100%; display: flex; flex-direction: column; border-left: 1px solid rgba(236,238,255,.18); background: linear-gradient(155deg, rgba(35,36,42,.98), rgba(17,18,21,.99) 65%); box-shadow: -20px 0 60px rgba(0,0,0,.38); }.record-drawer > header { min-height: 74px; display: flex; align-items: center; gap: 10px; padding: 10px 14px; border-bottom: 1px solid var(--kit-line); }.record-drawer > header > div { min-width: 0; display: grid; flex: 1; gap: 2px; }.record-drawer > header strong { overflow: hidden; font-size: 15px; text-overflow: ellipsis; white-space: nowrap; }.record-drawer > header small { color: var(--kit-muted); font-size: 11px; }.back-button { display: none; }.record-drawer-content { flex: 1; overflow-y: auto; padding: 17px 18px; }.record-section-label { display: block; padding: 10px 0 8px; }.detail-value { min-height: 51px; display: flex; align-items: center; justify-content: space-between; gap: 14px; border-bottom: 1px solid var(--kit-line-soft); }.detail-value > span { color: var(--kit-muted); font-size: 12px; }.detail-value > strong { text-align: right; font-size: 12px; font-weight: 590; }.detail-value .status-pill { min-height: 28px; }.record-activity { display: flex; align-items: start; gap: 10px; margin-top: 21px; padding: 13px; border: 1px solid var(--kit-line); border-radius: 12px; background: rgba(255,255,255,.025); }.record-activity .status-dot { margin-top: 5px; flex: none; }.record-activity > div { display: grid; gap: 3px; }.record-activity strong { font-size: 12px; }.record-activity small { color: var(--kit-muted); font-size: 10px; }.record-drawer-actions { display: grid; grid-template-columns: .8fr 1.2fr; gap: 8px; padding: 12px 16px calc(12px + env(safe-area-inset-bottom)); border-top: 1px solid var(--kit-line); background: rgba(14,15,18,.94); }.record-drawer-actions .kit-button { min-height: 48px; }
.action-sheet-overlay { align-items: flex-end; padding: 0; }.row-action-sheet { width: 100%; padding: 10px 16px calc(16px + env(safe-area-inset-bottom)); border: 1px solid rgba(236,238,255,.2); border-bottom: 0; border-radius: 22px 22px 0 0; background: linear-gradient(155deg, rgba(36,37,43,.99), rgba(18,19,22,.99)); box-shadow: 0 -18px 60px rgba(0,0,0,.48); }.row-action-sheet > header { display: flex; align-items: center; justify-content: space-between; padding: 0 2px 10px; border-bottom: 1px solid var(--kit-line-soft); }.row-action-sheet > header strong { font-size: 15px; }.row-action-sheet > button { width: 100%; min-height: 52px; display: flex; align-items: center; gap: 11px; padding: 0 8px; border: 0; border-bottom: 1px solid var(--kit-line-soft); color: var(--kit-text); background: transparent; text-align: left; font-size: 14px; }.row-action-sheet > button:last-child { border-bottom: 0; }.row-action-sheet > button.destructive-action { color: #e3a3aa; }
.detail-overlay-enter-active, .detail-overlay-leave-active, .action-sheet-overlay-enter-active, .action-sheet-overlay-leave-active { transition: opacity .18s ease; }.detail-overlay-enter-active .record-drawer, .detail-overlay-leave-active .record-drawer { transition: transform .22s cubic-bezier(.2,.7,.2,1); }.detail-overlay-enter-from, .detail-overlay-leave-to, .action-sheet-overlay-enter-from, .action-sheet-overlay-leave-to { opacity: 0; }.detail-overlay-enter-from .record-drawer, .detail-overlay-leave-to .record-drawer { transform: translateX(22px); }.action-sheet-overlay-enter-active .row-action-sheet, .action-sheet-overlay-leave-active .row-action-sheet { transition: transform .22s cubic-bezier(.2,.7,.2,1); }.action-sheet-overlay-enter-from .row-action-sheet, .action-sheet-overlay-leave-to .row-action-sheet { transform: translateY(24px); }
@keyframes upload-progress { from { width: 28%; } to { width: 78%; } }
@media (min-width: 700px) { .savebar-demo { grid-template-columns: 1fr auto; align-items: center; }.savebar-demo > div { grid-template-columns: auto auto; }.detail-overlay { padding: 0; }.back-button { display: none; }.row-action-sheet { width: min(420px, calc(100vw - 40px)); margin: auto; border: 1px solid rgba(236,238,255,.2); border-radius: 18px; }.action-sheet-overlay { align-items: center; justify-content: center; padding: 20px; } }
@media (max-width: 699px) { .detail-overlay { align-items: flex-end; }.record-drawer { width: 100%; height: min(88dvh, 780px); border: 1px solid rgba(236,238,255,.2); border-bottom: 0; border-radius: 22px 22px 0 0; }.record-drawer > header { padding-top: 4px; }.back-button { display: inline-grid; }.detail-overlay-enter-active .record-drawer, .detail-overlay-leave-active .record-drawer { transition: transform .24s cubic-bezier(.2,.7,.2,1); }.detail-overlay-enter-from .record-drawer, .detail-overlay-leave-to .record-drawer { transform: translateY(24px); } }
@media (prefers-reduced-motion: reduce) { .upload-file-copy > i > b { animation: none; } }
</style>
