// entry.js is the editor bundle's source: CodeMirror's pieces, exported as
// window.vqCM for app.js (AD-R2). It holds no Vaquero behaviour; app.js
// does. build.sh bundles it into internal/web/static/vendor/editor.min.js.
import { WidgetType } from "@codemirror/view";

export {
  EditorView,
  ViewPlugin,
  Decoration,
  WidgetType,
  keymap,
  placeholder,
} from "@codemirror/view";
export {
  EditorState,
  EditorSelection,
  Compartment,
  StateField,
  StateEffect,
  Prec,
} from "@codemirror/state";
export { history, historyKeymap, defaultKeymap } from "@codemirror/commands";
export { syntaxTree, syntaxHighlighting } from "@codemirror/language";
export { markdownLanguage } from "@codemirror/lang-markdown";
export {
  autocompletion,
  completionKeymap,
  startCompletion,
  closeCompletion,
} from "@codemirror/autocomplete";
export { classHighlighter } from "@lezer/highlight";

// widget makes a WidgetType subclass from a plain object, so ES5 code can
// define widgets without class syntax. spec.toDOM(view) builds the element;
// spec.eq(other) and spec.ignoreEvent(event) are optional. The widget's
// own fields are copied from the object passed to the constructor:
//   var Chip = vqCM.widget({toDOM: function (view) { ... }});
//   Decoration.replace({widget: new Chip({name: "a.png"})});
export function widget(spec) {
  class W extends WidgetType {
    constructor(fields) {
      super();
      Object.assign(this, fields || {});
    }
    toDOM(view) {
      return spec.toDOM.call(this, view);
    }
    eq(other) {
      return spec.eq ? spec.eq.call(this, other) : false;
    }
    ignoreEvent(event) {
      return spec.ignoreEvent ? spec.ignoreEvent.call(this, event) : true;
    }
  }
  return W;
}
