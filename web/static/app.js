const form = document.querySelector('#search-form');
const description = document.querySelector('#description');
const lostDate = document.querySelector('#lost-date');
const station = document.querySelector('#station');
const stationList = document.querySelector('#stations-list');
const sampleButton = document.querySelector('#sample-button');
const submitButton = document.querySelector('#submit-button');
const counter = document.querySelector('#description-counter');
const resultSection = document.querySelector('#result-section');
const resultMessage = document.querySelector('#result-message');
const resultList = document.querySelector('#result-list');
const requestID = document.querySelector('#request-id');
const replyCheckForm = document.querySelector('#reply-check-form');
const replyRequestID = document.querySelector('#reply-request-id');
const replyCheckResult = document.querySelector('#reply-check-result');

const publicRequestStatusNames = {
  new: 'Заявка зарегистрирована',
  matched: 'Заявка передана оператору',
  reviewed: 'Оператор ответил',
  closed: 'Заявка закрыта',
};

function updateCounter() {
  counter.textContent = `${description.value.length} / 1500`;
}

function escapeHTML(value) {
  return String(value ?? '')
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;')
    .replaceAll("'", '&#039;');
}

async function loadStations() {
  try {
    const response = await fetch('/api/stations');
    const data = await response.json();
    if (!response.ok) throw new Error(data.error || 'Не удалось загрузить станции');
    stationList.replaceChildren();
    data.stations.forEach((item) => {
      const option = document.createElement('option');
      option.value = item.name;
      option.label = item.line_name;
      stationList.append(option);
    });
    station.disabled = false;
    sampleButton.disabled = false;
  } catch (_) {
    station.placeholder = 'Сервис не загрузил станции';
    sampleButton.disabled = true;
    showError('Не удалось загрузить справочник станций. Проверьте, что сервис запущен, и перезагрузите страницу.');
  }
}

function showError(message) {
  resultSection.hidden = false;
  requestID.hidden = true;
  resultMessage.textContent = message;
  resultList.innerHTML = '<div class="empty-state"><strong>Нужны корректные данные.</strong><span>Проверьте описание, дату и станцию.</span></div>';
}

function renderResult(payload) {
  resultSection.hidden = false;
  resultMessage.textContent = payload.message;
  resultList.replaceChildren();
  if (payload.request_id) {
    requestID.hidden = false;
    requestID.innerHTML = `Номер зарегистрированной заявки: <code>${escapeHTML(payload.request_id)}</code>`;
    replyRequestID.value = payload.request_id;
  } else {
    requestID.hidden = true;
  }

  const status = document.createElement('div');
  status.className = `empty-state ${payload.found ? 'empty-state--match' : 'empty-state--none'}`;
  status.innerHTML = payload.found
    ? '<strong>Возможные совпадения есть.</strong><span>Детали найденных вещей не отображаются в публичном сервисе. Оператор проверит заявку перед возвратом.</span>'
    : '<strong>Совпадений пока нет.</strong><span>Заявка сохранена. При появлении новых вещей оператор сможет повторно её проверить.</span>';
  resultList.append(status);
}

function renderReplyError(message) {
  replyCheckResult.innerHTML = `<div class="reply-card reply-card--empty"><strong>Не удалось получить ответ.</strong><span>${escapeHTML(message)}</span></div>`;
}

function renderReply(payload) {
  const status = publicRequestStatusNames[payload.status] || payload.status;
  const operatorResponse = payload.operator_response?.trim();
  const body = operatorResponse
    ? `<p class="reply-card__message">${escapeHTML(operatorResponse)}</p>`
    : '<p class="reply-card__message">Оператор пока не оставил ответ. Проверьте статус позже.</p>';
  replyCheckResult.innerHTML = `<div class="reply-card">
    <span class="reply-card__status">${escapeHTML(status)}</span>
    ${body}
    <span class="reply-card__note">Детали найденных вещей не отображаются в публичном сервисе.</span>
  </div>`;
}

form.addEventListener('submit', async (event) => {
  event.preventDefault();
  if (!description.value.trim() || !lostDate.value || !station.value.trim()) {
    showError('Заполните описание, дату и станцию.');
    return;
  }
  submitButton.disabled = true;
  submitButton.querySelector('span').textContent = 'Проверяем…';
  try {
    const response = await fetch('/api/search', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ description: description.value.trim(), lost_date: lostDate.value, station: station.value.trim() }),
    });
    const data = await response.json();
    if (!response.ok) {
      showError(data.error || 'Не удалось выполнить поиск.');
      return;
    }
    renderResult(data);
    resultSection.scrollIntoView({ behavior: 'smooth', block: 'start' });
  } catch (_) {
    showError('Нет соединения с API. Проверьте, что Go-сервер и PostgreSQL запущены.');
  } finally {
    submitButton.disabled = false;
    submitButton.querySelector('span').textContent = 'Проверить заявку';
  }
});

replyCheckForm.addEventListener('submit', async (event) => {
  event.preventDefault();
  const id = replyRequestID.value.trim();
  if (!id) {
    renderReplyError('Введите номер заявки.');
    replyRequestID.focus();
    return;
  }
  if (!/^\d{5,10}$/.test(id)) {
    renderReplyError('Номер заявки должен содержать от 5 до 10 цифр.');
    replyRequestID.focus();
    return;
  }
  replyCheckResult.innerHTML = '<div class="reply-card reply-card--empty"><span>Проверяем ответ оператора…</span></div>';
  try {
    const response = await fetch(`/api/requests/${encodeURIComponent(id)}`);
    const data = await response.json();
    if (!response.ok) {
      renderReplyError(data.error || 'Заявка не найдена.');
      return;
    }
    renderReply(data);
  } catch (_) {
    renderReplyError('Нет соединения с API. Проверьте, что сервис запущен.');
  }
});

sampleButton.addEventListener('click', () => {
  description.value = 'Потерял темно-синий рюкзак Nike с ноутбуком в сером чехле';
  lostDate.value = '2026-06-18';
  station.value = 'Новохохловская';
  updateCounter();
  description.focus();
});

description.addEventListener('input', updateCounter);
updateCounter();
loadStations();
