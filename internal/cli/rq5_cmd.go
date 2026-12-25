package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/LucasLuchetta/Damocline/internal/jsonartifact"
	"github.com/LucasLuchetta/Damocline/internal/rq5"
)

// rq5Cmd reads only local artifacts. A positive result is conditional
// statistical support, never a release or production-capacity certificate.
func rq5Cmd(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || (args[0] != "seal" && args[0] != "assess") {
		fmt.Fprintln(stderr, "usage: damocline rq5 seal --file draft.json --out sealed.json | rq5 assess --protocol sealed.json --campaign c1.json [--campaign c2.json ...] --out assessment.json")
		return 2
	}
	fs := flag.NewFlagSet("rq5 "+args[0], flag.ContinueOnError)
	fs.SetOutput(stderr)
	file := fs.String("file", "", "unsealed protocol draft")
	protocol := fs.String("protocol", "", "sealed protocol")
	out := fs.String("out", "", "new JSON output path (never overwrites)")
	peakUsers := fs.Int("peak-users", 0, "closed-loop peak demand in synthetic active VUs")
	peakStarts := fs.Int("peak-journeys-per-second", 0, "open-loop peak demand in scheduled starts/s")
	growth := fs.Float64("growth-percent", 0, "projected demand growth percent")
	reserve := fs.Float64("reserve-percent", 0, "additional reserve on projected demand percent")
	var paths stringList
	fs.Var(&paths, "campaign", "campaign evidence in predeclared execution order")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if len(fs.Args()) != 0 || *out == "" {
		fmt.Fprintln(stderr, "RQ-5 requires a new --out JSON path and no positional arguments")
		return 2
	}
	switch args[0] {
	case "seal":
		if *file == "" || *protocol != "" || len(paths) != 0 || *peakUsers != 0 || *peakStarts != 0 || *growth != 0 || *reserve != 0 {
			fmt.Fprintln(stderr, "rq5 seal requires --file and --out only")
			return 2
		}
		p, err := readRQ5Protocol(*file)
		if err == nil {
			p, err = rq5.Seal(p, time.Now())
		}
		if err == nil {
			err = writeNewRQ5JSON(*out, p)
		}
		if err != nil {
			fmt.Fprintf(stderr, "cannot seal RQ-5 protocol: %v\n", err)
			return 2
		}
		fmt.Fprintf(stdout, "Sealed protocol %s; %d campaigns x %d repetitions. Preserve the seal before collecting evidence.\n", p.ID, p.Campaigns, p.RepetitionsPerCampaign)
		return 0
	case "assess":
		if *protocol == "" || *file != "" || len(paths) > rq5.MaxCampaigns {
			fmt.Fprintln(stderr, "rq5 assess requires --protocol, at most 100 --campaign files, and --out")
			return 2
		}
		p, err := readRQ5Protocol(*protocol)
		if err == nil {
			err = rq5.Verify(p)
		}
		if err != nil {
			fmt.Fprintf(stderr, "cannot verify RQ-5 protocol: %v\n", err)
			return 2
		}
		if _, err := rq5.ResolveDemand(p, *peakUsers, *peakStarts, *growth, *reserve); err != nil {
			fmt.Fprintf(stderr, "cannot bind RQ-5 demand: %v\n", err)
			return 2
		}
		var artifacts [][]byte
		total := 0
		// Do not load arbitrary extra data when the predeclared count differs.
		if len(paths) == p.Campaigns {
			for _, path := range paths {
				raw, err := readRQ5File(path, min(rq5.MaxFileBytes, rq5.MaxTotalBytes-total))
				if err != nil {
					fmt.Fprintf(stderr, "cannot read campaign evidence: %v\n", err)
					return 2
				}
				total += len(raw)
				artifacts = append(artifacts, raw)
			}
		} else {
			artifacts = make([][]byte, len(paths))
		}
		assessment, err := rq5.AssessForDemand(p, artifacts, *peakUsers, *peakStarts, *growth, *reserve)
		if err == nil {
			err = writeNewRQ5JSON(*out, assessment)
		}
		if err != nil {
			fmt.Fprintf(stderr, "cannot assess RQ-5 evidence: %v\n", err)
			return 2
		}
		fmt.Fprintf(stdout, "RQ-5 statistical gate: %s\n%s\nAssessment: %s\nNo traffic generated; no capacity certification.\n", assessment.State, assessment.Reason, *out)
		fmt.Fprintf(stdout, "Exact demand: %d (%s); capacity evidence status: %s\n", assessment.Demand.Target, assessment.Demand.Mode, assessment.CapacityState)
		if assessment.ObservedState != "" {
			fmt.Fprintf(stdout, "Observed status: %s\n", assessment.ObservedState)
		}
		if assessment.State != "CONDITIONAL_STATISTICAL_SUPPORT" {
			return 1
		}
		return 0
	}
	return 2
}

func readRQ5Protocol(path string) (rq5.Protocol, error) {
	raw, err := readRQ5File(path, 64<<10)
	if err != nil {
		return rq5.Protocol{}, err
	}
	if err := jsonartifact.RejectDuplicateKeys(raw); err != nil {
		return rq5.Protocol{}, err
	}
	var p rq5.Protocol
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&p); err != nil {
		return rq5.Protocol{}, err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return rq5.Protocol{}, errors.New("protocol must contain exactly one JSON object")
	}
	return p, nil
}

func readRQ5File(path string, limit int) ([]byte, error) {
	if limit <= 0 {
		return nil, errors.New("RQ-5 input byte budget exhausted")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 || len(raw) > limit {
		return nil, errors.New("empty RQ-5 input or input byte budget exceeded")
	}
	return raw, nil
}

func writeNewRQ5JSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	if _, err = f.Write(append(data, '\n')); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(path)
	}
	return err
}
