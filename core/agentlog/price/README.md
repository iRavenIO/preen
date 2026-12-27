# core/agentlog/price

List prices of models per million tokens, to say what calls would cost at API prices. A person with a plan does not
pay them. `core/agentlog/store` and `core/serve` use it; it depends on `agentlog`.

`price.go` holds the table, the day it was read (`ReadOn`), the higher price of Claude Haiku 5.5 for a prompt over
100,000 tokens, the short names, and how a model id is matched: lower case, without `[1m]` and without a date.

```go
dollars, ok := price.Cost(usage.Model, usage)
```

A model that is not in the table has no price. None is guessed and no similar name stands for it. Only Claude
models are in the table. The table began as the one of Aviary, of the same owner and licence. A new price or model is
added here by hand with a new `ReadOn`. A cache write that is kept for an hour costs twice the input, for every model.

```sh
go -C core test -count=1 ./agentlog/price
```
