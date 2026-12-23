/* AmneziaWG panel — страница Server (Этап 4, пакет P4; ТЗ §5/§5.1):
   1) регенерация HeaderProtectionKey подтверждается диалогом с предупреждением
      о перевыдаче клиентских конфигов (контракт §12.5);
   2) правка Address/MTU подсвечивает блок перезапуска в форме Basic —
      чекбокс restart_ack остаётся в форме всегда, без JS он уходит обычным
      POST, а предупреждение сервера видно прямо в форме.
   Секции <details> и просмотр конфига тоже JS не требуют. */
(function () {
  'use strict';

  var form = document.getElementById('hpk-form');
  var dialog = document.getElementById('hpk-dialog');
  if (form && dialog) {
    // Чекбокс confirm — серверный шлюз регенерации (работает без JS);
    // диалог — JS-подтверждение. Триггер — click regenerate-кнопки: click
    // выполняется до интерактивной проверки required, поэтому диалог
    // открывается и с непройденной валидацией. Кнопка подтверждения в
    // диалоге отмечает чекбокс до отправки; cancel оставляет его снятым.
    var hpkGate = form.querySelector('input[name="confirm"]');
    var hpkStart = form.querySelector('button[type="submit"]');
    var hpkConfirmBtn = dialog.querySelector('button[form="hpk-form"]');
    if (hpkGate && hpkConfirmBtn) {
      hpkConfirmBtn.addEventListener('click', function () { hpkGate.checked = true; });
    }
    if (hpkStart) {
      hpkStart.addEventListener('click', function (ev) {
        if (typeof dialog.showModal !== 'function' || dialog.open) return;
        ev.preventDefault();
        dialog.showModal();
      });
    }
    // Страховка от нативной отправки в обход диалога (Enter и т.п.):
    // submit срабатывает только у валидной формы и пропускается, когда
    // диалог уже открыт (кнопка подтверждения), — путь диалога не блокируется.
    form.addEventListener('submit', function (ev) {
      if (typeof dialog.showModal !== 'function' || dialog.open) return;
      ev.preventDefault();
      dialog.showModal();
    });
  }

  // Остановка интерфейса: с JS действие открывает диалог подтверждения, без
  // JS остаётся нативное раскрытие с тем же видимым последствием и
  // именованной отправкой (preventDefault не вызывается без showModal).
  var stopDisclosure = document.getElementById('iface-stop-disclosure');
  var stopDialog = document.getElementById('iface-stop-dialog');
  if (stopDisclosure && stopDialog) {
    var stopSummary = stopDisclosure.querySelector('summary');
    if (stopSummary) {
      stopSummary.addEventListener('click', function (ev) {
        if (typeof stopDialog.showModal !== 'function') return;
        ev.preventDefault();
        stopDialog.showModal();
      });
    }
    var stopClose = stopDialog.querySelector('[data-dialog-close]');
    if (stopClose) {
      stopClose.addEventListener('click', function () { stopDialog.close(); });
    }
  }

  // Грязное состояние Address/MTU: блок перезапуска подсвечивается, пока
  // ввод отличается от действующего значения (возврат значения снимает
  // подсветку). Визуальный акцент — не замена серверного предупреждения.
  var basic = document.querySelector('form[action="/server/basic"]');
  var block = document.getElementById('restart-block');
  if (!basic || !block) return;

  var message = block.querySelector('[data-restart-message]');
  var quietText = message ? message.textContent : '';
  var names = ['address', 'mtu'];
  var initial = {};
  var inputs = [];
  names.forEach(function (name) {
    var input = basic.querySelector('[name="' + name + '"]');
    if (!input) return;
    initial[name] = input.value;
    inputs.push(input);
  });

  function refresh() {
    var dirty = inputs.some(function (input) {
      var name = input.getAttribute('name');
      return input.value !== initial[name];
    });
    block.classList.toggle('is-dirty', dirty);
    if (message) {
      var next = dirty ? message.getAttribute('data-dirty-message') : quietText;
      if (message.textContent !== next) message.textContent = next;
    }
  }

  inputs.forEach(function (input) {
    input.addEventListener('input', refresh);
  });
})();
