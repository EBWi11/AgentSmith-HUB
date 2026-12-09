package project

import (
	"AgentSmith-HUB/agent"
	"AgentSmith-HUB/common"
	"AgentSmith-HUB/input"
	"AgentSmith-HUB/output"
	"AgentSmith-HUB/rules_engine"
	"bufio"
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/bytedance/sonic"
)

const benchInAddr = "127.0.0.1:29160"
const benchOutAddr = "127.0.0.1:29161"

const hubABInput = "type: kafka\nkafka:\n  brokers: ['127.0.0.1:1']\n  topic: unused\n"

type benchABEvent struct {
	ID          int    `json:"bench_id"`
	Raw         string `json:"_raw"`
	Key         string `json:"list_key,omitempty"`
	Shifted     int64  `json:"shifted,omitempty"`
	Signal      string `json:"signal,omitempty"`
	Decision    string `json:"list_decision,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Pipeline    string `json:"cribl_pipe,omitempty"`
}

type benchABOracle struct {
	Raw          string `json:"raw"`
	Masked       string `json:"masked"`
	Shifted      int64  `json:"shifted"`
	Signal       string `json:"signal"`
	Fingerprint  string `json:"fingerprint"`
	Key          string `json:"list_key"`
	ListDecision string `json:"list_decision"`
}

func (record benchABOracle) output(profile string, id int) benchABEvent {
	result := benchABEvent{ID: id, Raw: record.Raw, Pipeline: "ab_shift"}
	switch profile {
	case "mask":
		result.Raw = record.Masked
	case "timestamp":
		result.Shifted = record.Shifted
	case "detect":
		result.Signal = record.Signal
		result.Fingerprint = record.Fingerprint
	case "lists":
		result.Key = record.Key
		result.Signal = record.ListDecision
	case "combo":
		result.Key = record.Key
		result.Raw = record.Masked
		result.Shifted = record.Shifted
		result.Signal = record.Signal
		result.Decision = record.ListDecision
		result.Fingerprint = record.Fingerprint
	}
	return result
}

func TestABHUBSubject(t *testing.T) {
	if os.Getenv("HUB_AB_MODE") != "subject" {
		t.Skip()
	}
	ctx := t.Context()
	common.Config = &common.HubConfig{}
	src, err := input.NewInput("", hubABInput, "ab_tcp")
	if err != nil {
		t.Fatal(err)
	}
	rules, err := os.ReadFile(os.Getenv("HUB_AB_RULES"))
	if err != nil {
		t.Fatal(err)
	}
	rs, err := rules_engine.NewRuleset("", string(rules), "shift")
	if err != nil {
		t.Fatal(err)
	}
	dst, err := output.NewOutput("", "type: print", "ab_memory")
	if err != nil {
		t.Fatal(err)
	}
	SetInput(src.Id, src)
	SetRuleset("shift", rs)
	SetOutput(dst.Id, dst)
	p := &Project{
		Id: "bench-ab", Status: common.StatusStopped,
		Config: &ProjectConfig{Content: "INPUT.ab_tcp -> RULESET.shift\nRULESET.shift -> OUTPUT.ab_memory"},
		Inputs: map[string]*input.Input{}, Outputs: map[string]*output.Output{},
		Rulesets: map[string]*rules_engine.Ruleset{}, Agents: map[string]*agent.Agent{},
		MsgChannels: map[string]*chan map[string]interface{}{},
	}
	// The transport bridge is attached only in the benchmark process. Throughput
	// still includes the production Project, rule executor and built-in functions.
	collectorErr := make(chan error, 1)
	outQueue := make(chan benchABEvent, 1024)
	go func() {
		conn, err := benchABDial(ctx, benchOutAddr)
		if err != nil {
			collectorErr <- err
			return
		}
		defer conn.Close()
		writer := bufio.NewWriterSize(conn, 64*1024)
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case e := <-outQueue:
				line, err := sonic.Marshal(e)
				if err == nil {
					_, err = writer.Write(line)
				}
				if err == nil {
					err = writer.WriteByte('\n')
				}
				if err != nil {
					collectorErr <- err
					return
				}
			case <-ticker.C:
				if err := writer.Flush(); err != nil {
					collectorErr <- err
					return
				}
			}
		}
	}()
	if err := p.startWithHook(true, func(p *Project) error {
		if err := src.StartForTesting(); err != nil {
			return err
		}
		src.SetStatus(common.StatusRunning, nil)
		for _, out := range p.GetProjectOutputs() {
			out.SetTestCollector(func(event map[string]interface{}) {
				id, _ := event["bench_id"].(float64)
				raw, _ := event["_raw"].(string)
				key, _ := event["list_key"].(string)
				shifted, _ := event["shifted"].(int64)
				signal, _ := event["signal"].(string)
				decision, _ := event["list_decision"].(string)
				fingerprint, _ := event["fingerprint"].(string)
				select {
				case outQueue <- benchABEvent{ID: int(id), Raw: raw, Key: key, Shifted: shifted, Signal: signal, Decision: decision, Fingerprint: fingerprint, Pipeline: "ab_shift"}:
				case <-ctx.Done():
				}
			})
			if err := out.StartForTesting(); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", benchInAddr)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				scanner := bufio.NewScanner(conn)
				for scanner.Scan() {
					var event map[string]interface{}
					if err := sonic.Unmarshal(scanner.Bytes(), &event); err != nil {
						select {
						case collectorErr <- err:
						default:
						}
						return
					}
					if !src.ProcessTestDataContext(ctx, event) {
						return
					}
				}
				if err := scanner.Err(); err != nil {
					select {
					case collectorErr <- err:
					default:
					}
				}
			}()
		}
	}()
	select {
	case err := <-collectorErr:
		t.Fatal(err)
	case <-ctx.Done():
	}
}

func benchABDial(ctx context.Context, address string) (net.Conn, error) {
	dialer := net.Dialer{Timeout: 500 * time.Millisecond}
	for {
		conn, err := dialer.DialContext(ctx, "tcp", address)
		if err == nil {
			return conn, nil
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("connect %s: %w", address, ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func benchABCgroupCPU(path string) (int64, error) {
	data, err := os.ReadFile(path + "/cpu.stat")
	if err != nil {
		return 0, err
	}
	for line := range bytes.Lines(data) {
		value, ok := bytes.CutPrefix(bytes.TrimSpace(line), []byte("usage_usec "))
		if ok {
			return strconv.ParseInt(string(value), 10, 64)
		}
	}
	return 0, fmt.Errorf("usage_usec missing")
}

func TestABDriver(t *testing.T) {
	if os.Getenv("HUB_AB_MODE") != "driver" {
		t.Skip()
	}
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Second)
	defer cancel()
	count, err := strconv.Atoi(os.Getenv("HUB_AB_COUNT"))
	if err != nil || count < 8 {
		t.Fatal("HUB_AB_COUNT must be a positive integer >= 8")
	}
	warm, err := strconv.Atoi(os.Getenv("HUB_AB_WARMUP"))
	if err != nil || warm < 8 {
		t.Fatal("HUB_AB_WARMUP must be a positive integer >= 8")
	}
	profile := os.Getenv("HUB_AB_PROFILE")
	switch profile {
	case "passthrough", "mask", "timestamp", "detect", "lists", "combo":
	default:
		t.Fatalf("unexpected profile: %q", profile)
	}
	source, err := os.Open(os.Getenv("HUB_AB_ORACLE"))
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	var corpus []benchABOracle
	scanner := bufio.NewScanner(source)
	for scanner.Scan() {
		var record benchABOracle
		if err := sonic.Unmarshal(scanner.Bytes(), &record); err != nil {
			t.Fatal(err)
		}
		corpus = append(corpus, record)
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if len(corpus) != 25567 {
		t.Fatalf("unexpected corpus size: %d", len(corpus))
	}
	const streams = 16
	var warmPayload, payload [streams]bytes.Buffer
	var inputBytes, payloadBytes int64
	for id := 1; id <= warm+count; id++ {
		record := corpus[(id-1)%len(corpus)]
		raw, err := sonic.Marshal(benchABEvent{ID: id, Raw: record.Raw, Key: record.Key})
		if err != nil {
			t.Fatal(err)
		}
		if (profile == "lists" || profile == "combo") && strings.ContainsRune(record.Raw, '\uFFFD') {
			// Keep the corpus's replacement character intact across TCP read boundaries.
			raw = bytes.ReplaceAll(raw, []byte("\uFFFD"), []byte(`\ufffd`))
		}
		if id <= warm {
			warmPayload[id%streams].Write(raw)
			warmPayload[id%streams].WriteByte('\n')
		} else {
			payload[id%streams].Write(raw)
			payload[id%streams].WriteByte('\n')
			inputBytes += int64(len(record.Raw))
			payloadBytes += int64(len(raw) + 1)
		}
	}
	listener, err := net.Listen("tcp", benchOutAddr)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	done := make(chan time.Time, 1)
	warmed := make(chan struct{}, 1)
	bad := make(chan error, 1)
	var receive, duplicates, outBytes atomic.Int64
	seen := make([]atomic.Bool, warm+count+1)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				scanner := bufio.NewScanner(conn)
				for scanner.Scan() {
					var e benchABEvent
					if err := sonic.Unmarshal(scanner.Bytes(), &e); err != nil {
						select {
						case bad <- err:
						default:
						}
						return
					}
					if e.ID == 0 && e == (benchABEvent{}) {
						continue
					} // TCP JSON connection header
					if e.ID < 1 || e.ID > count+warm {
						select {
						case bad <- fmt.Errorf("invalid ID %d", e.ID):
						default:
						}
						return
					}
					expect := corpus[(e.ID-1)%len(corpus)].output(profile, e.ID)
					if e != expect {
						select {
						case bad <- fmt.Errorf("ID %d invalid output: raw=%v list_key=%v shifted=%v signal=%v fingerprint=%v pipeline=%v",
							e.ID, e.Raw == expect.Raw, e.Key == expect.Key, e.Shifted == expect.Shifted, e.Signal == expect.Signal, e.Fingerprint == expect.Fingerprint, e.Pipeline == expect.Pipeline):
						default:
						}
						return
					}
					if e.ID > warm {
						outBytes.Add(int64(len(scanner.Bytes()) + 1))
					}
					if seen[e.ID].Swap(true) {
						duplicates.Add(1)
						select {
						case bad <- fmt.Errorf("duplicate ID %d", e.ID):
						default:
						}
						return
					}
					if n := receive.Add(1); n == int64(warm) {
						warmed <- struct{}{}
					} else if n == int64(count+warm) {
						done <- time.Now()
					}
				}
			}()
		}
	}()
	expectedWorkers := 1
	if os.Getenv("HUB_AB_SUBJECT") == "cribl" {
		expectedWorkers = 2
	}
	connections, assignment, err := benchABConnections(ctx, streams, expectedWorkers)
	if err != nil {
		t.Fatal(err)
	}
	for _, conn := range connections {
		defer conn.Close()
		if deadline, ok := ctx.Deadline(); ok {
			_ = conn.SetWriteDeadline(deadline)
		}
	}
	send := func(data *[streams]bytes.Buffer) <-chan error {
		errors := make(chan error, streams)
		var wg sync.WaitGroup
		for i, c := range connections {
			wg.Go(func() {
				_, err := c.Write(data[i].Bytes())
				if err != nil {
					errors <- err
				}
			})
		}
		go func() { wg.Wait(); close(errors) }()
		return errors
	}
	await := func(writes <-chan error, waitFor <-chan struct{}) {
		for {
			select {
			case err, open := <-writes:
				if open {
					t.Fatal(err)
				}
				writes = nil
			case <-waitFor:
				return
			case err := <-bad:
				t.Fatal(err)
			case <-ctx.Done():
				t.Fatalf("%s, received %d of %d", ctx.Err(), receive.Load(), warm+count)
			}
		}
	}
	await(send(&warmPayload), warmed)
	cpuPath := os.Getenv("HUB_AB_CGROUP")
	initial, err := benchABCgroupCPU(cpuPath)
	if err != nil {
		t.Fatal(err)
	}
	driverCPU := benchABProcessCPU()
	start := time.Now()
	sendResult := send(&payload)
	var end time.Time
	for end.IsZero() {
		select {
		case err, open := <-sendResult:
			if open {
				t.Fatal(err)
			}
			sendResult = nil
		case end = <-done:
		case err := <-bad:
			t.Fatal(err)
		case <-ctx.Done():
			t.Fatalf("%s, received %d of %d", ctx.Err(), receive.Load(), warm+count)
		}
	}
	final, err := benchABCgroupCPU(cpuPath)
	if err != nil {
		t.Fatal(err)
	}
	loadCPU := benchABProcessCPU() - driverCPU
	select {
	case err := <-bad:
		t.Fatal(err)
	case <-time.After(2250 * time.Millisecond):
	}
	if duplicates.Load() != 0 || receive.Load() != int64(count+warm) {
		t.Fatal("invalid final output counts")
	}
	elapsed := end.Sub(start).Seconds()
	cpuSeconds := float64(final-initial) / 1e6
	result, err := sonic.Marshal(map[string]interface{}{
		"subject": os.Getenv("HUB_AB_SUBJECT"), "profile": profile, "inputs": count, "outputs": receive.Load() - int64(warm),
		"records_per_s": float64(count) / elapsed, "elapsed_s": elapsed, "cpu_seconds": cpuSeconds,
		"cpu_equivalents": cpuSeconds / elapsed, "records_per_cpu_s": float64(count) / cpuSeconds,
		"mean_event_bytes": float64(inputBytes) / float64(count), "mean_wire_input_bytes": float64(payloadBytes) / float64(count),
		"corpus_lines": len(corpus), "duplicates": duplicates.Load(), "warmup": warm,
		"mean_wire_output_bytes": float64(outBytes.Load()) / float64(count),
		"load_cpu_equivalents":   loadCPU / elapsed, "connections": streams, "worker_connections": assignment,
	})
	if err != nil {
		t.Fatal(err)
	}
	fmt.Printf("BENCH_AB %s\n", result)
}

func benchABProcessCPU() float64 {
	var usage syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
		panic(err)
	}
	return float64(usage.Utime.Sec+usage.Stime.Sec) + float64(usage.Utime.Usec+usage.Stime.Usec)/1e6
}

func benchABConnections(ctx context.Context, streams, workers int) ([]net.Conn, map[string]int, error) {
	var pool []net.Conn
	var selected []net.Conn
	kept := make(map[net.Conn]bool)
	defer func() {
		for _, conn := range pool {
			if !kept[conn] {
				_ = conn.Close()
			}
		}
	}()
	// Without explicit assignment, two Cribl workers can receive a 12/4 split
	// under 16 otherwise identical streams. Balance the actual acceptors before
	// sending any benchmark traffic.
	pidPattern := regexp.MustCompile("pid=([0-9]+)")
	for attempt := 0; attempt < 4; attempt++ {
		for i := 0; i < streams; i++ {
			conn, err := benchABDial(ctx, benchInAddr)
			if err != nil {
				return nil, nil, err
			}
			pool = append(pool, conn)
		}
		for poll := 0; poll < 10; poll++ {
			result, err := exec.CommandContext(ctx, "ss", "-Htnp", "( sport = :29160 )").Output()
			if err != nil {
				return nil, nil, err
			}
			ownerByClient := make(map[string]string)
			for line := range bytes.Lines(result) {
				fields := strings.Fields(string(line))
				if len(fields) < 6 || fields[0] != "ESTAB" {
					continue
				}
				_, port, err := net.SplitHostPort(fields[4])
				if err != nil {
					continue
				}
				pid := pidPattern.FindStringSubmatch(strings.Join(fields[5:], " "))
				if len(pid) == 2 {
					ownerByClient[port] = pid[1]
				}
			}
			group := make(map[string][]net.Conn)
			for _, conn := range pool {
				_, port, err := net.SplitHostPort(conn.LocalAddr().String())
				if err != nil {
					return nil, nil, err
				}
				if pid, ok := ownerByClient[port]; ok {
					group[pid] = append(group[pid], conn)
				}
			}
			if len(group) == workers {
				perWorker := streams / workers
				counts := make(map[string]int)
				selected = selected[:0]
				for pid, connections := range group {
					if len(connections) >= perWorker {
						selected = append(selected, connections[:perWorker]...)
						counts[pid] = perWorker
					}
				}
				if len(selected) == streams {
					for _, conn := range selected {
						kept[conn] = true
					}
					return selected, counts, nil
				}
			}
			select {
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			case <-time.After(25 * time.Millisecond):
			}
		}
	}
	return nil, nil, fmt.Errorf("could not assign %d TCP connections evenly to %d workers", streams, workers)
}
