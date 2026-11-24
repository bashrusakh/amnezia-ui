/* AmneziaWG panel — страница Server (Этап 4, пакет 4.2; ТЗ §5/§5.1):
   регенерация HeaderProtectionKey подтверждается диалогом с предупреждением
   о перевыдаче клиентских конфигов (контракт §12.5).
   Без JS форма уходит обычным POST с confirm=regenerate — предупреждение
   видно прямо над кнопкой; секции <details> и просмотр конфига тоже JS не
   требуют. */
(function () {
  'use strict';

  var form = document.getElementById('hpk-form');
  var dialog = document.getElementById('hpk-dialog');
  if (!form || !dialog) return;

  form.addEventListener('submit', function (ev) {
    // Кнопка подтверждения внутри открытого диалога отправляет ту же форму:
    // её submit проходит без перехвата (dialog.open == true).
    if (typeof dialog.showModal !== 'function' || dialog.open) return;
    ev.preventDefault();
    dialog.showModal();
  });
})();
