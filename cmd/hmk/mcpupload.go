package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// browser_upload: an agent attaches files to a page's file field. The
// page's own chooser is the person's (the app shows them an open panel), so
// the files are set straight on the <input type=file> through DevTools
// (DOM.setFileInputFiles), as a person choosing them would: the page sees
// input and change events. A button or drop zone that opens a chooser of
// its own is clicked with the chooser caught (uploadHookJS), so the agent
// can use whatever the person would click.
//
// The files are checked from this process, which runs as the agent (in its
// sandbox, if it has one): an agent attaches only what it could read.

type browserUploadArgs struct {
	browserTarget
	Paths []string `json:"paths" jsonschema:"the files to attach: absolute paths, or relative to your working directory"`
}

// uploadPaths makes each path absolute and checks it's a file this process
// can read.
func uploadPaths(paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, errors.New("give the paths of the files to attach")
	}
	home, _ := os.UserHomeDir()
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if rest, ok := strings.CutPrefix(p, "~/"); ok && home != "" {
			p = filepath.Join(home, rest)
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			return nil, err
		}
		st, err := os.Stat(abs)
		if err != nil {
			return nil, fmt.Errorf("can't attach %s: %w", p, pathErr(err))
		}
		if !st.Mode().IsRegular() {
			return nil, fmt.Errorf("can't attach %s: it isn't a file", p)
		}
		f, err := os.Open(abs)
		if err != nil {
			return nil, fmt.Errorf("can't attach %s: %w", p, pathErr(err))
		}
		f.Close()
		out = append(out, abs)
	}
	return out, nil
}

// evalObject runs JavaScript that returns an element, and returns a
// DevTools handle on it ("" for null).
func (s *mcpServer) evalObject(ctx context.Context, pane, expr string) (string, error) {
	raw, err := s.cdp(ctx, pane, "Runtime.evaluate", map[string]any{"expression": expr, "awaitPromise": true})
	if err != nil {
		return "", err
	}
	var r struct {
		Result struct {
			ObjectID string `json:"objectId"`
		} `json:"result"`
		Exception *struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return "", err
	}
	if r.Exception != nil {
		return "", fmt.Errorf("the page threw: %s", r.Exception.Text)
	}
	return r.Result.ObjectID, nil
}

// callOn runs a function with this as the object, decoding its result into out.
func (s *mcpServer) callOn(ctx context.Context, pane, object, fn string, out any) error {
	raw, err := s.cdp(ctx, pane, "Runtime.callFunctionOn", map[string]any{
		"objectId": object, "functionDeclaration": fn, "returnByValue": true, "awaitPromise": true,
	})
	if err != nil {
		return err
	}
	var r struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		Exception *struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return err
	}
	if r.Exception != nil {
		return fmt.Errorf("the page threw: %s", r.Exception.Text)
	}
	if out == nil || len(r.Result.Value) == 0 {
		return nil
	}
	return json.Unmarshal(r.Result.Value, out)
}

// fileInput finds the file field to attach to, without clicking: the
// target itself, the field its label is for, or the only one inside it;
// with no target, the page's only one. Text names the field by its label.
func (s *mcpServer) fileInput(ctx context.Context, t browserTarget) (string, error) {
	args, _ := json.Marshal([]any{t.Ref, t.Selector, t.Text})
	return s.evalObject(ctx, t.PaneID, "("+fileInputJS+")(..."+string(args)+")")
}

// caughtInput clicks the target, catching any file chooser it opens, and
// returns the field the chooser was for ("" if none opened). Failing that,
// the only file field in the nearest part of the page around the target
// that has one.
func (s *mcpServer) caughtInput(ctx context.Context, t browserTarget) (string, error) {
	p, err := s.locate(ctx, t)
	if err != nil {
		return "", err
	}
	if obj, err := s.evalObject(ctx, t.PaneID, "("+fileInputJS+")(0, '', '', window.__hammockTarget)"); err != nil || obj != "" {
		return obj, err
	}
	if err := s.eval(ctx, t.PaneID, uploadHookJS, nil); err != nil {
		return "", err
	}
	defer s.eval(context.WithoutCancel(ctx), t.PaneID, uploadUnhookJS, nil)
	if err := s.click(ctx, t.PaneID, p.X, p.Y); err != nil {
		return "", err
	}
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		if obj, err := s.evalObject(ctx, t.PaneID, "window.__hammockUpload && window.__hammockUpload.el"); err != nil || obj != "" {
			return obj, err
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
	return s.evalObject(ctx, t.PaneID, nearestFileInputJS)
}

type fileField struct {
	Name     string `json:"name"`
	Accept   string `json:"accept"`
	Multiple bool   `json:"multiple"`
}

func (s *mcpServer) registerUpload(server *mcp.Server) {
	addTool(s, server, &mcp.Tool{
		Name: "browser_upload",
		Description: "Attach files from this computer to a file field in a browser pane, where a person would choose them in a file panel. " +
			"Target the file field, its upload button or its drop zone (by ref, selector or text); leave the target out if the page has only one file field. " +
			"The page gets the files as if the person had chosen them; submit or upload them as the page asks. Only attach files the user meant to share with that site.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, a browserUploadArgs) (*mcp.CallToolResult, any, error) {
		if err := s.browserPane(ctx, a.PaneID, true, "attach files to the page"); err != nil {
			return nil, nil, err
		}
		paths, err := uploadPaths(a.Paths)
		if err != nil {
			return nil, nil, err
		}
		obj, err := s.fileInput(ctx, a.browserTarget)
		if err != nil {
			return nil, nil, err
		}
		if obj == "" && (a.Ref != 0 || a.Selector != "" || a.Text != "") {
			if obj, err = s.caughtInput(ctx, a.browserTarget); err != nil {
				return nil, nil, err
			}
		}
		if obj == "" {
			return nil, nil, s.noFileField(ctx, a.browserTarget)
		}
		defer s.cdp(context.WithoutCancel(ctx), a.PaneID, "Runtime.releaseObject", map[string]any{"objectId": obj})
		var field fileField
		if err := s.callOn(ctx, a.PaneID, obj, fileFieldJS, &field); err != nil {
			return nil, nil, err
		}
		if len(paths) > 1 && !field.Multiple {
			return nil, nil, fmt.Errorf("the file field %q takes one file, not %d", field.Name, len(paths))
		}
		if _, err := s.cdp(ctx, a.PaneID, "DOM.setFileInputFiles", map[string]any{"files": paths, "objectId": obj}); err != nil {
			return nil, nil, err
		}
		// Chromium reads the files only when the page does: try now, so a
		// file it can't read is said here, not lost in the page's upload.
		var got []struct {
			Name  string `json:"name"`
			Size  int64  `json:"size"`
			Error string `json:"error"`
		}
		if err := s.callOn(ctx, a.PaneID, obj, readFilesJS, &got); err != nil {
			return nil, nil, err
		}
		var names, bad []string
		for _, f := range got {
			if f.Error != "" {
				bad = append(bad, f.Name+" ("+f.Error+")")
			}
			names = append(names, fmt.Sprintf("%s (%d bytes)", f.Name, f.Size))
		}
		if len(bad) > 0 {
			return nil, nil, fmt.Errorf("attached, but the browser can't read %s: check Hammock's access to that folder in System Settings ▸ Privacy & Security", strings.Join(bad, ", "))
		}
		msg := "Attached " + strings.Join(names, ", ") + " to the page's file field"
		if field.Name != "" {
			msg += fmt.Sprintf(" %q", field.Name)
		}
		if field.Accept != "" {
			msg += " (it accepts " + field.Accept + ")"
		}
		return textResult(msg), nil, nil
	})
}

// noFileField says why there's nothing to attach to, listing the page's
// file fields when there are several to choose from.
func (s *mcpServer) noFileField(ctx context.Context, t browserTarget) error {
	var fields []fileField
	_ = s.eval(ctx, t.PaneID, listFileInputsJS, &fields)
	if len(fields) == 0 {
		if t.Ref == 0 && t.Selector == "" && t.Text == "" {
			return errors.New("the page has no file field: click what opens its upload (browser_snapshot), then try again")
		}
		return errors.New("that didn't ask for a file, and the page has no file field near it: target the upload button or drop zone itself")
	}
	b, _ := json.Marshal(fields)
	if t.Ref == 0 && t.Selector == "" && t.Text == "" {
		return fmt.Errorf("the page has %d file fields: say which, by ref, selector or text (its upload button or label). They are: %s", len(fields), b)
	}
	return fmt.Errorf("that didn't ask for a file: target one of the page's file fields (by its upload button, label or a selector): %s", b)
}

// fileInputJS: the file field a target means without clicking it (see
// fileInput); el instead of a ref, selector or text when given.
const fileInputJS = `(ref, sel, text, el) => {
  const isFile = e => e instanceof HTMLInputElement && e.type === 'file';
  const own = e => {
    if (!e) return null;
    if (isFile(e)) return e;
    if (e.control && isFile(e.control)) return e.control;
    const ins = e.querySelectorAll ? e.querySelectorAll('input[type=file]') : [];
    return ins.length === 1 ? ins[0] : null;
  };
  if (el) return own(el);
  const all = [...document.querySelectorAll('input[type=file]')];
  if (ref) return own((window.__hammockEls || [])[ref - 1]);
  if (sel) return own(document.querySelector(sel));
  if (!text) return all.length === 1 ? all[0] : null;
  const clean = s => (s || '').replace(/\s+/g, ' ').trim();
  return all.find(i => [...(i.labels || [])].some(l => clean(l.innerText) === text) ||
    clean(i.getAttribute('aria-label')) === text || clean(i.getAttribute('title')) === text) || null;
}`

// nearestFileInputJS: the only file field in the nearest part of the page
// around the clicked target that has any (a drop zone's hidden input).
const nearestFileInputJS = `(() => {
  for (let e = window.__hammockTarget; e && e !== document.documentElement; e = e.parentElement) {
    const ins = e.querySelectorAll('input[type=file]');
    if (ins.length) return ins.length === 1 ? ins[0] : null;
  }
  return null;
})()`

// uploadHookJS catches the next file chooser the page opens: from its script
// (input.click(), input.showPicker(), the field made on the spot) or a click
// reaching a file field (itself, or through its label). The field is kept in
// __hammockUpload.el and no chooser opens. uploadUnhookJS puts it all back.
const uploadHookJS = `(() => {
  if (window.__hammockUpload) return;
  const st = window.__hammockUpload = {el: null};
  const P = HTMLInputElement.prototype;
  const isFile = e => e instanceof HTMLInputElement && e.type === 'file';
  const take = e => isFile(e) && !st.el ? (st.el = e, true) : isFile(e) && st.el === e;
  st.click = P.click;
  st.showPicker = P.showPicker;
  P.click = function () { if (take(this)) return; return st.click.call(this); };
  if (st.showPicker) P.showPicker = function () { if (take(this)) return; return st.showPicker.call(this); };
  st.onclick = e => { if (take(e.target)) e.preventDefault(); };
  window.addEventListener('click', st.onclick, true);
})()`

const uploadUnhookJS = `(() => {
  const st = window.__hammockUpload;
  if (!st) return;
  const P = HTMLInputElement.prototype;
  P.click = st.click;
  if (st.showPicker) P.showPicker = st.showPicker;
  window.removeEventListener('click', st.onclick, true);
  delete window.__hammockUpload;
})()`

// fileFieldJS describes the field (this).
const fileFieldJS = `function () {
  const clean = s => (s || '').replace(/\s+/g, ' ').trim();
  const lab = this.labels && this.labels[0] ? this.labels[0].innerText : '';
  return {name: clean(this.getAttribute('aria-label') || lab || this.title || this.name || this.id).slice(0, 80),
    accept: this.accept || '', multiple: !!this.multiple};
}`

// readFilesJS reads the first byte of each file now on the field (this).
const readFilesJS = `async function () {
  return Promise.all([...this.files].map(f => f.slice(0, 1).arrayBuffer().then(
    () => ({name: f.name, size: f.size}), e => ({name: f.name, size: f.size, error: String(e && e.message || e)}))));
}`

const listFileInputsJS = `[...document.querySelectorAll('input[type=file]')].map(i => {
  const clean = s => (s || '').replace(/\s+/g, ' ').trim();
  const lab = i.labels && i.labels[0] ? i.labels[0].innerText : '';
  return {name: clean(i.getAttribute('aria-label') || lab || i.title || i.name || i.id).slice(0, 80), accept: i.accept || '', multiple: !!i.multiple};
})`

// pathErr is a file error without the path, which the message already has.
func pathErr(err error) error {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}
