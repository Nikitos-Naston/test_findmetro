const reloadButton = document.querySelector('#reload-button');
const operatorStatus = document.querySelector('#operator-status');
const form = document.querySelector('#found-item-form');
const itemStation = document.querySelector('#item-station');
const stationList = document.querySelector('#operator-stations-list');
const operatorMessage = document.querySelector('#operator-message');
const itemSubmit = document.querySelector('#item-submit');
const itemsTable = document.querySelector('#items-table-body');
const requestsTable = document.querySelector('#requests-table-body');
const requestSearchForm = document.querySelector('#request-search-form');
const requestIDSearch = document.querySelector('#request-id-search');
const requestSearchButton = document.querySelector('#request-search-button');
const requestSearchReset = document.querySelector('#request-search-reset');
const itemSearchForm = document.querySelector('#item-search-form');
const itemIDSearch = document.querySelector('#item-id-search');
const itemSearchButton = document.querySelector('#item-search-button');
const itemSearchReset = document.querySelector('#item-search-reset');

const foundDate = document.querySelector('#found-date');
const itemCategory = document.querySelector('#item-category');
const itemColor = document.querySelector('#item-color');
const itemLocation = document.querySelector('#item-location');
const itemBrand = document.querySelector('#item-brand');
const itemDescription = document.querySelector('#item-description');
const itemKeywords = document.querySelector('#item-keywords');

const dateTimeFormatter = new Intl.DateTimeFormat('ru-RU', { dateStyle: 'short', timeStyle: 'short' });
const requestStatusNames = {
  new: 'Новая',
  matched: 'Есть кандидаты',
  reviewed: 'Ответ отправлен',
  closed: 'Закрыта',
};
let requestFilterID = '';
let itemFilterID = '';

function headers() {
  return { 'Content-Type': 'application/json' };
}

function escapeHTML(value) {
  return String(value ?? '')
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;')
    .replaceAll("'", '&#039;');
}

function statusClass(status) {
  return `status status--${escapeHTML(status)}`;
}

function statusName(status) {
  return requestStatusNames[status] || status;
}

function showMessage(text, isError = false) {
  operatorMessage.textContent = text;
  operatorMessage.className = `operator-message${isError ? ' operator-message--error' : ''}`;
}

function plural(count, one, few, many) {
  const mod10 = count % 10;
  const mod100 = count % 100;
  if (mod10 === 1 && mod100 !== 11) return one;
  if (mod10 >= 2 && mod10 <= 4 && !(mod100 >= 12 && mod100 <= 14)) return few;
  return many;
}

function candidatesLabel(count) {
  return `${count} ${plural(count, 'кандидат', 'кандидата', 'кандидатов')}`;
}

function requestURL() {
  if (!requestFilterID) return '/api/admin/requests';
  return `/api/admin/requests/${encodeURIComponent(requestFilterID)}`;
}

function itemsURL() {
  if (!itemFilterID) return '/api/admin/items';
  return `/api/admin/items/${encodeURIComponent(itemFilterID)}`;
}

function isPositiveNumericID(value) {
  return /^[1-9]\d{0,18}$/.test(value);
}

function formatDateTime(value) {
  if (!value) return '';
  const parsed = new Date(value);
  return Number.isNaN(parsed.getTime()) ? '' : dateTimeFormatter.format(parsed);
}

async function loadStations() {
  const response = await fetch('/api/stations');
  const data = await response.json();
  if (!response.ok) throw new Error(data.error || 'Не удалось загрузить станции');
  stationList.replaceChildren();
  data.stations.forEach((station) => {
    const option = document.createElement('option');
    option.value = station.name;
    option.label = station.line_name;
    stationList.append(option);
  });
  itemStation.disabled = false;
}

async function api(path, options = {}) {
  const response = await fetch(path, { ...options, headers: { ...headers(), ...(options.headers || {}) } });
  const data = await response.json();
  if (!response.ok) throw new Error(data.error || 'Ошибка запроса');
  return data;
}

function renderItems(items) {
  if (!items.length) {
    const text = itemFilterID ? 'Вещь с таким ID не найдена.' : 'В базе пока нет вещей.';
    itemsTable.innerHTML = `<tr><td colspan="6">${text}</td></tr>`;
    return;
  }
  itemsTable.innerHTML = items.map((item) => {
    const nextActions = [];
    if (item.status === 'stored') nextActions.push(`<button data-status="claimed" data-id="${item.id}">Забронирована</button>`);
    if (item.status === 'claimed') nextActions.push(`<button data-status="returned" data-id="${item.id}">Возвращена</button>`);
    if (item.status !== 'archived') nextActions.push(`<button data-status="archived" data-id="${item.id}">Архив</button>`);
    return `<tr>
      <td>${item.id}</td>
      <td><strong>${escapeHTML(item.category)}</strong>${item.brand ? ` · ${escapeHTML(item.brand)}` : ''}<br><span>${escapeHTML(item.description)}</span></td>
      <td>${escapeHTML(item.found_date)}<br>${escapeHTML(item.station)}</td>
      <td>${escapeHTML(item.location)}</td>
      <td><span class="${statusClass(item.status)}">${escapeHTML(item.status)}</span></td>
      <td><div class="table-actions">${nextActions.join('')}</div></td>
    </tr>`;
  }).join('');
}

function renderMatch(candidate) {
  const item = candidate.item;
  const name = [item.color, item.category, item.brand].filter(Boolean).join(' ');
  const reasons = Array.isArray(candidate.reasons) && candidate.reasons.length
    ? `<ul class="match-card__reasons">${candidate.reasons.map((reason) => `<li>${escapeHTML(reason)}</li>`).join('')}</ul>`
    : '';
  return `<article class="match-card">
    <div class="match-card__top">
      <div class="match-card__title">#${item.id} · ${escapeHTML(name || item.category)}</div>
      <span class="match-card__score">${candidate.score}%</span>
    </div>
    <div class="match-card__meta">
      ${escapeHTML(item.found_date)} · ${escapeHTML(item.station)} · <span class="${statusClass(item.status)}">${escapeHTML(item.status)}</span><br>
      ${escapeHTML(item.location)}<br>
      ${escapeHTML(item.description)}
    </div>
    ${reasons}
  </article>`;
}

function renderMatches(request) {
  const matches = Array.isArray(request.matches) ? request.matches : [];
  if (!matches.length) {
    return '<span class="matches-empty">Подходящие товары не найдены.</span>';
  }
  const summary = `<strong>${candidatesLabel(request.matches_count || matches.length)}</strong>${request.best_match_score ? ` · лучший результат ${request.best_match_score}%` : ''}`;
  return `${summary}<div class="match-list">${matches.map(renderMatch).join('')}</div>`;
}

function renderResponseEditor(request) {
  const requestID = escapeHTML(request.id);
  const selectedStatus = request.status || 'reviewed';
  const options = Object.entries(requestStatusNames).map(([value, label]) =>
    `<option value="${value}"${value === selectedStatus ? ' selected' : ''}>${label}</option>`
  ).join('');
  const existingResponse = request.operator_response || '';
  const sentAt = formatDateTime(request.responded_at);
  const responseState = existingResponse
    ? `<p class="response-meta">Последнее изменение: ${escapeHTML(sentAt || 'сейчас')}</p>`
    : '<p class="response-meta">Ответ ещё не отправлен.</p>';

  return `<div class="request-response-editor">
    <textarea class="request-response-input" data-response-for="${requestID}" maxlength="2000" placeholder="Например: Заявка проверена. Пожалуйста, обратитесь в бюро находок и назовите дополнительные признаки вещи.">${escapeHTML(existingResponse)}</textarea>
    ${responseState}
    <div class="response-controls">
      <select class="request-status-select" data-status-for="${requestID}" aria-label="Статус заявки">
        ${options}
      </select>
      <button class="response-save-button" type="button" data-save-response="${requestID}">Сохранить ответ</button>
    </div>
  </div>`;
}

function renderRequests(requests) {
  if (!requests.length) {
    const text = requestFilterID ? 'Заявка с таким ID не найдена.' : 'Публичных заявок ещё нет.';
    requestsTable.innerHTML = `<tr><td colspan="6">${text}</td></tr>`;
    return;
  }
  requestsTable.innerHTML = requests.map((request) => `<tr>
    <td>${formatDateTime(request.created_at)}</td>
    <td><strong>${escapeHTML(request.description)}</strong><span class="request-id--operator">ID: <code title="${escapeHTML(request.id)}">${escapeHTML(request.id)}</code></span></td>
    <td>${escapeHTML(request.lost_date)}<br>${escapeHTML(request.station)}</td>
    <td><span class="${statusClass(request.status)}">${escapeHTML(statusName(request.status))}</span></td>
    <td>${renderMatches(request)}</td>
    <td>${renderResponseEditor(request)}</td>
  </tr>`).join('');
}

async function reloadData() {
  reloadButton.disabled = true;
  requestSearchButton.disabled = true;
  requestSearchReset.disabled = true;
  itemSearchButton.disabled = true;
  itemSearchReset.disabled = true;

  const loadingParts = [];
  if (itemFilterID) loadingParts.push('ищем вещь по ID');
  if (requestFilterID) loadingParts.push('ищем заявку по ID');
  operatorStatus.textContent = loadingParts.length ? `${loadingParts.join(' и ')}…` : 'Загружаем данные…';

  const [itemsResult, requestsResult] = await Promise.allSettled([
    api(itemsURL()),
    api(requestURL()),
  ]);

  if (itemsResult.status === 'fulfilled') {
    const items = Array.isArray(itemsResult.value.items)
      ? itemsResult.value.items
      : itemsResult.value.item ? [itemsResult.value.item] : [];
    renderItems(items);
  } else {
    itemsTable.innerHTML = `<tr><td colspan="6">${escapeHTML(itemsResult.reason.message)}</td></tr>`;
  }

  if (requestsResult.status === 'fulfilled') {
    renderRequests(requestsResult.value.requests);
  } else {
    requestsTable.innerHTML = `<tr><td colspan="6">${escapeHTML(requestsResult.reason.message)}</td></tr>`;
  }

  if (itemsResult.status === 'fulfilled' && requestsResult.status === 'fulfilled') {
    const items = Array.isArray(itemsResult.value.items)
      ? itemsResult.value.items
      : itemsResult.value.item ? [itemsResult.value.item] : [];
    const requests = requestsResult.value.requests || [];
    const statusParts = [];
    statusParts.push(itemFilterID ? `Найдена вещь по ID: #${items[0]?.id ?? itemFilterID}.` : `Вещей загружено: ${items.length}.`);
    statusParts.push(requestFilterID
      ? `Найдена заявка по ID. Подходящих товаров: ${requests[0]?.matches_count ?? 0}.`
      : `Заявок загружено: ${requests.length}.`);
    operatorStatus.textContent = statusParts.join(' ');
  } else {
    const errors = [itemsResult, requestsResult]
      .filter((result) => result.status === 'rejected')
      .map((result) => result.reason.message);
    operatorStatus.textContent = errors.join(' ');
  }

  reloadButton.disabled = false;
  requestSearchButton.disabled = false;
  requestSearchReset.disabled = !requestFilterID;
  itemSearchButton.disabled = false;
  itemSearchReset.disabled = !itemFilterID;
}

itemsTable.addEventListener('click', async (event) => {
  const button = event.target.closest('button[data-id]');
  if (!button) return;
  button.disabled = true;
  try {
    await api(`/api/admin/items/${button.dataset.id}`, {
      method: 'PATCH',
      body: JSON.stringify({ status: button.dataset.status }),
    });
    showMessage('Статус вещи обновлён.');
    await reloadData();
  } catch (error) {
    showMessage(error.message, true);
    button.disabled = false;
  }
});

requestsTable.addEventListener('click', async (event) => {
  const button = event.target.closest('button[data-save-response]');
  if (!button) return;

  const requestID = button.dataset.saveResponse;
  const row = button.closest('tr');
  const responseInput = row.querySelector(`[data-response-for="${requestID}"]`);
  const statusSelect = row.querySelector(`[data-status-for="${requestID}"]`);
  const operatorResponse = responseInput.value.trim();

  if (!operatorResponse) {
    operatorStatus.textContent = 'Введите текст ответа пользователю перед сохранением.';
    responseInput.focus();
    return;
  }

  button.disabled = true;
  button.textContent = 'Сохраняем…';
  try {
    await api(`/api/admin/requests/${encodeURIComponent(requestID)}`, {
      method: 'PATCH',
      body: JSON.stringify({ status: statusSelect.value, operator_response: operatorResponse }),
    });
    operatorStatus.textContent = 'Ответ оператора сохранён. Пользователь увидит только статус и этот текст по номеру заявки.';
    await reloadData();
  } catch (error) {
    operatorStatus.textContent = error.message;
    button.disabled = false;
    button.textContent = 'Сохранить ответ';
  }
});

form.addEventListener('submit', async (event) => {
  event.preventDefault();
  const fields = [foundDate, itemStation, itemCategory, itemColor, itemLocation, itemDescription];
  if (fields.some((field) => !field.value.trim())) {
    showMessage('Заполните все обязательные поля.', true);
    return;
  }
  itemSubmit.disabled = true;
  itemSubmit.textContent = 'Добавляем…';
  try {
    const keywords = itemKeywords.value.split(',').map((value) => value.trim()).filter(Boolean);
    await api('/api/admin/items', {
      method: 'POST',
      body: JSON.stringify({
        found_date: foundDate.value,
        station: itemStation.value.trim(),
        location: itemLocation.value.trim(),
        category: itemCategory.value.trim(),
        color: itemColor.value.trim(),
        brand: itemBrand.value.trim(),
        description: itemDescription.value.trim(),
        keywords,
      }),
    });
    form.reset();
    showMessage('Найденная вещь добавлена и участвует в поиске.');
    await reloadData();
  } catch (error) {
    showMessage(error.message, true);
  } finally {
    itemSubmit.disabled = false;
    itemSubmit.textContent = 'Добавить вещь';
  }
});

itemSearchForm.addEventListener('submit', async (event) => {
  event.preventDefault();
  const value = itemIDSearch.value.trim();
  if (!value) {
    operatorStatus.textContent = 'Введите ID найденной вещи или нажмите «Все вещи». ID виден в первом столбце таблицы.';
    itemIDSearch.focus();
    return;
  }
  if (!isPositiveNumericID(value)) {
    operatorStatus.textContent = 'ID вещи должен содержать только цифры и быть больше нуля.';
    itemIDSearch.focus();
    return;
  }
  itemFilterID = value;
  await reloadData();
});

itemSearchReset.addEventListener('click', async () => {
  itemFilterID = '';
  itemIDSearch.value = '';
  await reloadData();
});

requestSearchForm.addEventListener('submit', async (event) => {
  event.preventDefault();
  const value = requestIDSearch.value.trim();
  if (!value) {
    operatorStatus.textContent = 'Введите ID заявки или нажмите «Все заявки». ID выдаётся пользователю после отправки формы.';
    requestIDSearch.focus();
    return;
  }
  if (!/^\d{5,10}$/.test(value)) {
    operatorStatus.textContent = 'ID заявки должен содержать от 5 до 10 цифр.';
    requestIDSearch.focus();
    return;
  }
  requestFilterID = value;
  await reloadData();
});

requestSearchReset.addEventListener('click', async () => {
  requestFilterID = '';
  requestIDSearch.value = '';
  await reloadData();
});

reloadButton.addEventListener('click', reloadData);

(async () => {
  const today = new Date();
  foundDate.value = `${today.getFullYear()}-${String(today.getMonth() + 1).padStart(2, '0')}-${String(today.getDate()).padStart(2, '0')}`;
  try {
    await loadStations();
    await reloadData();
  } catch (error) {
    operatorStatus.textContent = error.message;
  }
})();
