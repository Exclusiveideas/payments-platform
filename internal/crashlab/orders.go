package crashlab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"payments-platform/internal/notify"
)

// Every order gets its own amount, so we can tell orders apart at the bank.
// Every tenth order uses the card that is always declined.
func amountOf(order int) int64  { return 1_000_000 + int64(order) }
func isDeclined(order int) bool { return order%10 == 0 }

// Every fourth order or so is refunded. The shop asks for the same amount twice,
// as two separate refunds. Both are more than half, so only one of them can fit.
func isRefunded(order int) bool { return order%4 == 3 }
func refundOf(order int) int64  { return 600_000 + int64(order) }

// SendOrders acts as the shoppers. A shopper keeps retrying until we say yes,
// and every fifth order is sent twice at the same moment. It also acts as the
// shop, which refunds some orders as soon as they are paid.
func (l *Lab) SendOrders(ctx context.Context) (resends int64, err error) {
	client := &http.Client{Timeout: time.Second}
	var next, again atomic.Int64
	var wg, refunds sync.WaitGroup
	for range l.opts.Shoppers {
		wg.Go(func() {
			for ctx.Err() == nil {
				order := int(next.Add(1))
				if order > l.opts.Orders {
					return
				}
				var taps sync.WaitGroup
				if order%5 == 0 {
					taps.Go(func() { _, _ = l.sendOrder(ctx, client, order) })
				}
				payment, err := l.sendOrder(ctx, client, order)
				for err != nil && ctx.Err() == nil {
					again.Add(1)
					time.Sleep(50 * time.Millisecond)
					payment, err = l.sendOrder(ctx, client, order)
				}
				taps.Wait()
				if isRefunded(order) {
					for _, key := range []string{"a", "b"} {
						refunds.Go(func() { l.sendRefund(ctx, client, order, payment, key) })
					}
				}
				time.Sleep(rand.N(l.opts.Pause))
			}
		})
	}
	wg.Wait()
	refunds.Wait()
	return again.Load(), ctx.Err()
}

const (
	goodCard     = "4242424242424242"
	declinedCard = "4000000000000002"
)

func (l *Lab) sendOrder(ctx context.Context, client *http.Client, order int) (paymentID string, err error) {
	card := goodCard
	if isDeclined(order) {
		card = declinedCard
	}
	return postOrder(ctx, client, l.anyServer(), l.apiKey, strconv.Itoa(order), amountOf(order), card)
}

// sendRefund asks until we say yes, or until the other refund has won. Before
// the order is paid, the answer is 409 and it asks again.
func (l *Lab) sendRefund(ctx context.Context, client *http.Client, order int, payment, key string) {
	body := fmt.Sprintf(`{"amount": %d}`, refundOf(order))
	for ctx.Err() == nil {
		status, _, err := post(ctx, client, l.anyServer(), l.apiKey, "/v1/payments/"+payment+"/refunds", key, body)
		if err == nil && (status == http.StatusCreated || status == http.StatusOK || status == http.StatusUnprocessableEntity) {
			return
		}
		sleep(ctx, 100*time.Millisecond)
	}
}

func (l *Lab) anyServer() (addr string) { return l.servers[rand.IntN(Servers)].addr }

// postOrder sends one order to one server. No error means that it's saved.
func postOrder(ctx context.Context, client *http.Client, addr, apiKey, key string, amount int64, card string) (paymentID string, err error) {
	body := fmt.Sprintf(`{"amount": %d, "card_number": "%s"}`, amount, card)
	status, paymentID, err := post(ctx, client, addr, apiKey, "/v1/payments", key, body)
	if err == nil && status != http.StatusCreated && status != http.StatusOK {
		err = fmt.Errorf("status %d", status)
	}
	return paymentID, err
}

// post sends a request to one server, and returns the id in the reply.
func post(ctx context.Context, client *http.Client, addr, apiKey, path, key, body string) (status int, id string, err error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+addr+path, strings.NewReader(body))
	if err != nil {
		return 0, "", err
	}
	r.Header.Set("Authorization", "Bearer "+apiKey)
	r.Header.Set("Idempotency-Key", key)
	resp, err := client.Do(r)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	var reply struct{ ID string }
	err = json.NewDecoder(resp.Body).Decode(&reply)
	return resp.StatusCode, reply.ID, err
}

// WaitUntilDone returns once no job is left. Things keep breaking meanwhile.
func (l *Lab) WaitUntilDone(ctx context.Context) error {
	for ctx.Err() == nil {
		var left, saved int
		err := l.pool.QueryRow(ctx, `select (select count(*) from jobs), (select count(*) from payments)`).Scan(&left, &saved)
		if err == nil && left == 0 {
			if saved != l.opts.Orders {
				return fmt.Errorf("%d payments saved for %d orders", saved, l.opts.Orders)
			}
			return nil
		}
		// A shop that fails twice normally waits 5 minutes or more for the next
		// try. Skip that wait: we're testing crashes, not patience.
		_, _ = l.pool.Exec(ctx, `update jobs set run_at = now()
			where kind = 'notify_shop' and run_at > now() + interval '10 seconds'`)
		time.Sleep(200 * time.Millisecond) // an error here is just the database being down
	}
	return errors.New("orders were still waiting when time ran out")
}

// shopServer is the shop's side of notifications. It writes down which ones it
// got for each payment and refund, and loses 5% of its replies, so some are sent twice.
type shopServer struct {
	secret []byte

	mu     sync.Mutex
	heard  map[string]map[string]bool // payment or refund id and event -> notification ids
	forged int
	total  int
}

func (s *shopServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	var event struct {
		Type string
		Data struct{ ID string }
	}
	if err != nil || json.Unmarshal(body, &event) != nil {
		return // a killed server can leave half a message
	}
	id := r.Header.Get("webhook-id")
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.Header.Get("webhook-signature") != notify.Sign(s.secret, id, r.Header.Get("webhook-timestamp"), string(body)) {
		s.forged++
		return
	}
	s.total++
	key := event.Data.ID + " " + event.Type
	if s.heard[key] == nil {
		s.heard[key] = map[string]bool{}
	}
	s.heard[key][id] = true
	if rand.Float64() < 0.05 {
		panic(http.ErrAbortHandler)
	}
}
