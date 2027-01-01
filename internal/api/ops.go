package api

import (
	"context"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/csjony/gin-inventory-api/internal/inventory"
)

type countBody struct {
	Counted *int64 `json:"counted" binding:"required"`
	Note    string `json:"note" binding:"max=200"`
}

func (s *Server) countStock(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var body countBody
	if !bind(c, &body) {
		return
	}
	p, diff, err := s.store.CountStock(c.Request.Context(), id, *body.Counted, body.Note)
	if err != nil {
		s.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"product": p, "difference": diff})
}

func (s *Server) productHistory(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	days := 60
	if n, err := strconv.Atoi(c.Query("days")); err == nil && n >= 7 && n <= 180 {
		days = n
	}
	h, err := s.store.ProductHistory(c.Request.Context(), id, days)
	if err != nil {
		s.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": h})
}

type statusBody struct {
	Status string `json:"status" binding:"required,oneof=packed shipped cancelled"`
}

func (s *Server) setOrderStatus(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var body statusBody
	if !bind(c, &body) {
		return
	}
	o, err := s.store.SetOrderStatus(c.Request.Context(), id, body.Status)
	if err != nil {
		s.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, seen(c, *o))
}

func (s *Server) stockLevels(c *gin.Context) {
	levels, err := s.store.StockLevels(c.Request.Context())
	if err != nil {
		s.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": levels})
}

func (s *Server) dashboard(c *gin.Context) {
	d, err := s.store.Dashboard(c.Request.Context())
	if err != nil {
		s.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, d)
}

func (s *Server) listSuppliers(c *gin.Context) {
	sups, err := s.store.ListSuppliers(c.Request.Context())
	if err != nil {
		s.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": sups})
}

type supplierBody struct {
	Name         string `json:"name" binding:"required,max=120"`
	Email        string `json:"email" binding:"omitempty,email,max=254"`
	LeadTimeDays int64  `json:"lead_time_days" binding:"min=0,max=180"`
}

func (s *Server) createSupplier(c *gin.Context) {
	var body supplierBody
	if !bind(c, &body) {
		return
	}
	sup, err := s.store.CreateSupplier(c.Request.Context(), body.Name, body.Email, body.LeadTimeDays)
	if err != nil {
		s.fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, sup)
}

func (s *Server) listPOs(c *gin.Context) {
	pos, err := s.store.ListPurchaseOrders(c.Request.Context(), c.Query("open") == "1", 200)
	if err != nil {
		s.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": pos})
}

type poBody struct {
	SupplierID string `json:"supplier_id" binding:"required"`
	Note       string `json:"note" binding:"max=500"`
	Submit     bool   `json:"submit"`
	Lines      []struct {
		ProductID string `json:"product_id" binding:"required"`
		Quantity  int64  `json:"quantity" binding:"required,min=1"`
	} `json:"lines" binding:"required,min=1,max=100,dive"`
}

func (s *Server) createPO(c *gin.Context) {
	var body poBody
	if !bind(c, &body) {
		return
	}
	sid, err := bson.ObjectIDFromHex(body.SupplierID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "supplier_id must be a supplier id"})
		return
	}
	items := make([]inventory.POItem, 0, len(body.Lines))
	for _, l := range body.Lines {
		pid, err := bson.ObjectIDFromHex(l.ProductID)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "product_id must be a product id"})
			return
		}
		items = append(items, inventory.POItem{ProductID: pid, Quantity: l.Quantity})
	}
	ctx := c.Request.Context()
	po, err := s.store.CreatePurchaseOrder(ctx, sid, items, body.Note)
	if err == nil && body.Submit {
		po, err = s.store.SubmitPurchaseOrder(ctx, po.ID)
	}
	if err != nil {
		s.fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, po)
}

func (s *Server) getPO(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	po, err := s.store.GetPurchaseOrder(c.Request.Context(), id)
	if err != nil {
		s.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, po)
}

func (s *Server) submitPO(c *gin.Context) { s.poAction(c, s.store.SubmitPurchaseOrder) }
func (s *Server) cancelPO(c *gin.Context) { s.poAction(c, s.store.CancelPurchaseOrder) }

func (s *Server) poAction(c *gin.Context, fn func(context.Context, bson.ObjectID) (*inventory.PurchaseOrder, error)) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	po, err := fn(c.Request.Context(), id)
	if err != nil {
		s.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, po)
}

type receiveBody struct {
	// Lines maps product id to units received; empty receives everything outstanding.
	Lines map[string]int64 `json:"lines"`
	// Version is the purchase order as the caller read it; 0 skips the check.
	Version int64 `json:"version" binding:"min=0"`
}

func (s *Server) receivePO(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var body receiveBody
	if c.Request.ContentLength != 0 && !bind(c, &body) {
		return
	}
	received := map[bson.ObjectID]int64{}
	for k, v := range body.Lines {
		pid, err := bson.ObjectIDFromHex(k)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "lines must be keyed by product id"})
			return
		}
		if v != 0 {
			received[pid] = v
		}
	}
	if len(body.Lines) > 0 && len(received) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "nothing to receive"})
		return
	}
	po, err := s.store.ReceivePurchaseOrder(c.Request.Context(), id, received, body.Version)
	if err != nil {
		s.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, po)
}

func (s *Server) reorderSuggestions(c *gin.Context) {
	groups, err := s.store.ReorderSuggestions(c.Request.Context())
	if err != nil {
		s.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": groups})
}
