/*
 * For tests: with latefail.on, a commit fails after vdb.so has asked Go, and
 * before PostgreSQL commits. List it in front of vdb: PostgreSQL calls what was
 * registered first last.
 */
#include "postgres.h"
#include "access/xact.h"
#include "fmgr.h"
#include "utils/guc.h"

PG_MODULE_MAGIC;

static bool on;

static void
cb(XactEvent e, void *arg)
{
	if (on && e == XACT_EVENT_PRE_COMMIT)
		ereport(ERROR, (errmsg("the commit fails late")));
}

void
_PG_init(void)
{
	DefineCustomBoolVariable("latefail.on", "fail every commit late", NULL, &on, false, PGC_USERSET, 0, NULL, NULL, NULL);
	RegisterXactCallback(cb, NULL);
}
