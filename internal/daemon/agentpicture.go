package daemon

import (
	"errors"
	"io"
	"os"

	"github.com/homegrownsw/hammock/internal/agentview"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
	"github.com/homegrownsw/hammock/internal/regfile"
)

// errNoPicture is all anyone's told about a message's picture that can't be
// shown: not whether there's a file there.
var errNoPicture = errors.New("can't show that picture")

// pictureFiles is the files a message's picture may be, and the folder the
// session works in. The message is read without w.mu: it may take a while.
func (w *agentWatch) pictureFiles(blockID, addr string) (paths []string, dir string) {
	b, dirs, dir := w.pictureBlock(blockID)
	if b == nil {
		return nil, ""
	}
	home, _ := os.UserHomeDir()
	return w.pictures.Files(b, addr, dirs, home), dir
}

// pictureBlock is a copy of a block, the folders its pictures' addresses may
// be from, and the one the session works in.
func (w *agentWatch) pictureBlock(id string) (b *pb.AgentBlock, dirs []string, dir string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.parser == nil {
		return nil, nil, ""
	}
	dirs = []string{w.dir}
	if p, ok := w.parser.(agentview.Placer); ok {
		if d := p.Dir(id); d != "" && d != w.dir {
			dirs = []string{d, w.dir}
		}
	}
	blocks := w.parser.Blocks()
	for i := len(blocks) - 1; i >= 0; i-- {
		if b := blocks[i]; b.Id == id {
			return &pb.AgentBlock{Kind: b.Kind, Tool: b.Tool, Text: b.Text, Input: b.Input, Output: b.Output}, dirs, w.dir
		}
	}
	return nil, nil, ""
}

// readPicture reads the first of paths that's a picture, by its content: for
// everyone, whatever their role. The address is whatever a message says, and
// an agent repeats what it reads.
func readPicture(paths []string, dir string) (mediaType string, data []byte, err error) {
	for _, p := range paths {
		if mt, data, err := readPictureFile(p, dir); err == nil {
			return mt, data, nil
		}
	}
	return "", nil, errNoPicture
}

func readPictureFile(path, dir string) (string, []byte, error) {
	f, st, err := regfile.OpenLocal(path, dir)
	if err != nil {
		return "", nil, err
	}
	defer f.Close()
	if st.Size() > agentFileLimit {
		return "", nil, regfile.ErrTooLarge
	}
	head := make([]byte, 512)
	n, err := io.ReadFull(f, head)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return "", nil, err
	}
	head = head[:n]
	mt := agentview.ImageType(head)
	if mt == "" && !agentview.MaybeSVG(head) {
		return "", nil, errNoPicture
	}
	rest, err := regfile.Read(f, agentFileLimit-int64(n))
	if err != nil {
		return "", nil, err
	}
	data := append(head, rest...)
	if mt == "" {
		if mt = agentview.ImageType(data); mt == "" {
			return "", nil, errNoPicture
		}
	}
	return mt, data, nil
}
