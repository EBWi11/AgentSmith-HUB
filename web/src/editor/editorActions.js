import monaco from '../monaco-loader.js';
import { formatDocumentIndentation } from './documentIndentation.js';

export function registerEditorActions(editor) {
  const format = editor.addAction({
    id: 'smart-format',
    label: 'Smart Format Document',
    precondition: '!editorReadonly',
    keybindingContext: 'editorTextFocus',
    keybindings: [
      monaco.KeyMod.CtrlCmd | monaco.KeyMod.Shift | monaco.KeyCode.KeyF
    ],
    contextMenuGroupId: 'navigation',
    contextMenuOrder: 1.5,
    run: function(editor) {
      const model = editor.getModel();
      if (!model || editor.getRawOptions().readOnly) return;
      const source = model.getValue();
      const { insertSpaces, tabSize } = model.getOptions();
      const unit = insertSpaces ? ' '.repeat(tabSize) : '\t';
      const formatted = formatDocumentIndentation(model.getLanguageId(), source, unit);
      if (source !== formatted) {
        editor.pushUndoStop();
        editor.executeEdits('smart-format', [{ range: model.getFullModelRange(), text: formatted }]);
        editor.pushUndoStop();
      }
    }
  });

  const comment = editor.addAction({
    id: 'toggle-smart-comment',
    label: 'Toggle Smart Comment',
    precondition: '!editorReadonly',
    keybindingContext: 'editorTextFocus',
    keybindings: [
      monaco.KeyMod.CtrlCmd | monaco.KeyCode.Slash
    ],
    contextMenuGroupId: 'navigation',
    contextMenuOrder: 3.5,
    run: function(editor) {
      const style = editor.getModel()?.getLanguageId() === 'xml' ? 'blockComment' : 'commentLine';
      return editor.getAction('editor.action.' + style)?.run();
    }
  });

  const suggest = editor.addAction({
    id: 'trigger-suggest',
    label: 'Trigger Suggest',
    precondition: '!editorReadonly',
    keybindingContext: 'editorTextFocus',
    keybindings: [
      monaco.KeyMod.CtrlCmd | monaco.KeyCode.Space
    ],
    run: function(editor) {
      editor.trigger('keyboard', 'editor.action.triggerSuggest', {});
    }
  });
  editor.onDidDispose(() => {
    format.dispose();
    comment.dispose();
    suggest.dispose();
  });
}
