package httpserver

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/bitmagnet-io/bitmagnet/internal/httpserver"
	"github.com/bitmagnet-io/bitmagnet/internal/importer"
	"github.com/bitmagnet-io/bitmagnet/internal/lazy"
	"github.com/gin-gonic/gin"
	"go.uber.org/fx"
	"go.uber.org/zap"
)

type Params struct {
	fx.In
	Importer lazy.Lazy[importer.Importer]
	Logger   *zap.SugaredLogger
}

type Result struct {
	fx.Out
	Option httpserver.Option `group:"http_server_options"`
}

func New(p Params) Result {
	return Result{
		Option: &builder{
			importer: p.Importer,
			logger:   p.Logger.Named("importer"),
		},
	}
}

const ImportIDHeader = "X-Import-Id"

type builder struct {
	importer lazy.Lazy[importer.Importer]
	logger   *zap.SugaredLogger
}

func (builder) Key() string {
	return "import"
}

func (b builder) Apply(e *gin.Engine) error {
	i, err := b.importer.Get()
	if err != nil {
		return err
	}

	e.POST("/import", func(ctx *gin.Context) {
		b.handle(ctx, i)
	})

	return nil
}

// scanItems reads JSONL from r line by line and hands each decoded item to
// handle. It accepts "\n" and "\r\n" endings and a final line without a
// trailing newline, skips blank lines, and stops at the first invalid line so
// no later data is persisted. bufio.Reader.ReadBytes is unbounded, so a single
// line may exceed any fixed scanner buffer.
func scanItems(r io.Reader, handle func(importer.Item) error) error {
	br := bufio.NewReader(r)
	for {
		line, err := br.ReadBytes('\n')
		if trimmed := bytes.TrimRight(line, "\r\n"); len(trimmed) > 0 {
			var item importer.Item
			if err := json.Unmarshal(trimmed, &item); err != nil {
				return err
			}
			if err := handle(item); err != nil {
				return err
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

func (b builder) handle(ctx *gin.Context, i importer.Importer) {
	importID := ctx.Request.Header.Get(ImportIDHeader)
	if importID == "" {
		importID = strconv.FormatUint(uint64(time.Now().Unix()), 10)
	}

	ai := i.New(ctx, importer.Info{
		ID: importID,
	})

	count := 0
	writeCount := func() {
		_, _ = fmt.Fprintf(ctx.Writer, "%d items imported\n", count)
	}
	scanErr := scanItems(ctx.Request.Body, func(item importer.Item) error {
		if err := ai.Import(item); err != nil {
			b.logger.Errorw("error importing item", "error", err)
			ctx.Status(400)
			_, _ = ctx.Writer.WriteString(err.Error())

			return err
		}

		count++
		if count%1_000 == 0 {
			writeCount()

			if count%10_000 == 0 {
				ctx.Writer.Flush()
			}
		}

		return nil
	})
	if scanErr != nil {
		b.logger.Errorw("error adding item", "error", scanErr)
		if ctx.Writer.Status() != 400 {
			ctx.Status(400)
			_, _ = ctx.Writer.WriteString(scanErr.Error())
		}

		return
	}

	ai.Drain()

	if err := ai.Close(); err != nil {
		b.logger.Errorw("error closing import", "error", err)
		ctx.Status(400)
		_, _ = ctx.Writer.WriteString(err.Error())

		return
	}

	ctx.Status(200)
	writeCount()

	_, _ = ctx.Writer.WriteString("import complete\n")
}
