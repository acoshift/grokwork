package bot

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"slices"
	"strings"

	"github.com/acoshift/grokwork/internal/history"
)

// Files that a person sends to a project's agent. The agent has no file tools and never
// hears where a file is: each has an id, which the chat's own tools take.

// chatFilesMax is how much one chat keeps, since it has no end. The oldest files go first.
const chatFilesMax = 200 << 20

// ErrChatFile is for an id that is none of this conversation's files. It is the same for
// a file of another chat, and one from before the last New conversation.
var ErrChatFile = errors.New("there is no such file in this conversation: use an id from a message in it")

// ErrChatFileGone is for a file that made room for newer ones.
var ErrChatFileGone = errors.New("this file is not kept any more, to make room for newer ones: ask for it again if you need it")

// withChatFileIDs names the files of one message. It is called once for each message, as
// its turn starts or as it is recorded without one.
func withChatFileIDs(files []savedAttachment) []savedAttachment {
	files = slices.Clone(files)
	for i := range files {
		files[i].ID = "f_" + strings.ToLower(rand.Text()[:10])
	}
	return files
}

// promptWithChatFiles is promptWithAttachments for a chat.
func promptWithChatFiles(prompt string, files []savedAttachment) string {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		prompt = "(No text, only files.)"
	}
	var sb strings.Builder
	sb.WriteString(prompt)
	sb.WriteString("\n\nFiles that came with this message. Open one with chat_file_read:\n")
	for _, f := range files {
		fmt.Fprintf(&sb, "- %s: %q, %s\n", f.ID, f.Filename, formatBytes(f.Size))
	}
	return strings.TrimSpace(sb.String())
}

// chatFile is one file of a conversation. turn is 0 while the message is being answered.
type chatFile struct {
	history.Attachment
	turn int
	path string
}

// findChatFile looks only in the chat threadID, and there only since the last New
// conversation: what came before is what the person asked the agent to forget.
func (b *Bot) findChatFile(threadID, id string) (chatFile, error) {
	id = strings.TrimSpace(id)
	if id == "" || !b.isProjectAgentUnit(threadID) {
		return chatFile{}, ErrChatFile
	}
	for _, f := range b.runAttachments(threadID) {
		if f.ID == id {
			return chatFile{Attachment: attachmentMeta([]savedAttachment{f})[0], path: f.Path}, nil
		}
	}
	if b.history == nil {
		return chatFile{}, ErrChatFile
	}
	th, err := b.history.Get(threadID)
	if err != nil {
		log.Printf("warn: chat file thread=%s: %v", threadID, err)
		return chatFile{}, errors.New("could not read the files of this chat")
	}
	for i, t := range slices.Backward(th.Turns) {
		if isNewConversation(t) {
			break
		}
		for _, a := range t.Attachments {
			if a.ID != id {
				continue
			}
			if a.Gone {
				return chatFile{}, ErrChatFileGone
			}
			return chatFile{Attachment: a, turn: i + 1}, nil
		}
	}
	return chatFile{}, ErrChatFile
}

// OpenChatFile opens a file that the person sent in this conversation.
func (b *Bot) OpenChatFile(threadID, id string) (*os.File, history.Attachment, error) {
	f, err := b.findChatFile(threadID, id)
	if err != nil {
		return nil, history.Attachment{}, err
	}
	var file *os.File
	if f.turn > 0 {
		file, _, err = b.history.OpenFile(threadID, f.turn, f.Name)
	} else if file, err = os.Open(f.path); errors.Is(err, os.ErrNotExist) {
		// Its turn ended just now, and the file moved into the history.
		if f, err = b.findChatFile(threadID, id); err == nil && f.turn > 0 {
			file, _, err = b.history.OpenFile(threadID, f.turn, f.Name)
		}
	}
	if err != nil {
		log.Printf("warn: open chat file thread=%s: %v", threadID, pathless(err))
		return nil, history.Attachment{}, ErrChatFileGone
	}
	return file, f.Attachment, nil
}

// pathless drops the path of a file error, whose last part is the name of a private file.
func pathless(err error) error {
	if p, ok := errors.AsType[*os.PathError](err); ok {
		return p.Err
	}
	return err
}

// StageChatFiles copies files of this conversation for a session or a case to start with.
// They are copies, so nothing that a session does to its files reaches the chat. cleanup
// has the SaveWebAttachments contract.
func (b *Bot) StageChatFiles(threadID string, ids []string) (paths []string, cleanup func(), err error) {
	uploads := make([]WebUpload, 0, len(ids))
	for _, id := range ids {
		f, err := b.findChatFile(threadID, id)
		if err != nil {
			return nil, func() {}, err
		}
		uploads = append(uploads, WebUpload{Filename: f.Name, Size: f.Size, Open: func() (io.ReadCloser, error) {
			file, _, err := b.OpenChatFile(threadID, id)
			return file, err
		}})
	}
	return b.SaveWebAttachments(uploads)
}

// limitChatFiles makes room after a turn that had files.
func (b *Bot) limitChatFiles(threadID string, files []savedAttachment) {
	if len(files) == 0 || b.history == nil || !b.isProjectAgentUnit(threadID) {
		return
	}
	if err := b.history.LimitFiles(threadID, chatFilesMax); err != nil {
		log.Printf("warn: limit chat files thread=%s: %v", threadID, err)
	}
}
