package database

import (
	"github.com/egoist/mygo/ui"
	database "larik/internal/desktop/plugins/database/data"
)

type ObjectMenuActions struct {
	Open, OpenStructure, CopyFunction, CopyCreation, ExportCSV func()
	CopyText                                                   func(string)
}

func ObjectMenu(m *ui.Menu, object database.Table, driver string, actions ObjectMenuActions) {
	isFunction := database.IsFunction(object.Type)
	if isFunction {
		m.Item("Open Definition").OnClick(func() {
			actions.Open()
		})
	} else {
		m.Item("Open").OnClick(func() {
			actions.Open()
		})
		m.Item("Open Structure").OnClick(func() {
			actions.OpenStructure()
		})
	}
	m.Separator()
	// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
	if m.Item("Copy Name").Chosen() && actions.CopyText != nil {
		actions.CopyText(object.Name)
	}
	m.Submenu("Copy Script As", func(sub *ui.Menu) {
		if isFunction {
			sub.Item("Function Definition").OnClick(func() {
				actions.CopyFunction()
			})
			return
		}
		// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
		if sub.Item("SELECT statement").Chosen() && actions.CopyText != nil {
			actions.CopyText(database.SelectStatement(driver, object.Schema, object.Name))
		}
		sub.Item("Creation").OnClick(func() {
			actions.CopyCreation()
		})
	})
	if !isFunction {
		m.Submenu("Export", func(sub *ui.Menu) {
			sub.Item("CSV").OnClick(func() {
				actions.ExportCSV()
			})
		})
	}
}
